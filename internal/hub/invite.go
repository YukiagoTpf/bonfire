package hub

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/YukiagoTpf/bonfire/internal/certpin"
	"github.com/YukiagoTpf/bonfire/internal/protocol"
	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// Adding machines and devices from the app (docs/protocol.md §9.7,
// docs/architecture.md §13.3): an owner asks for the same one-time code
// `firelink kindle` makes, with the commands that use it.

// InviteTTL is how long a pairing code lasts.
const InviteTTL = 10 * time.Minute

const (
	invitesPerDevice = 20
	inviteWindow     = 10 * time.Minute
	maxInviteName    = 64
)

// Address is how machines and devices reach this hub: what goes into
// pairing links and install commands.
type Address struct {
	// The hub's URL, e.g. https://hub.example.com:8443.
	URL string
	// Self-signed hubs only: the certificate's pin (sha256:<hex>), and the
	// SHA-256 of its public key as curl's --pinnedpubkey takes it
	// (sha256//<base64>).
	Pin    string
	KeyPin string
}

// Check says whether the address can go into links and scripts: an http(s)
// URL with nothing a shell or PowerShell would read as code.
func (a Address) Check() error {
	u, err := url.Parse(a.URL)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("hub url %q is not an http(s) URL", a.URL)
	}
	if strings.ContainsAny(a.URL, "'\"`$\\ \t\r\n;&|<>(){}") {
		return fmt.Errorf("hub url %q has characters scripts cannot carry", a.URL)
	}
	if (a.Pin == "") != (a.KeyPin == "") {
		return errors.New("a self-signed hub needs both pins")
	}
	if a.Pin != "" && !certpin.Valid(a.Pin) {
		return fmt.Errorf("bad pin %q", a.Pin)
	}
	if a.KeyPin != "" && (!strings.HasPrefix(a.KeyPin, "sha256//") || strings.ContainsAny(a.KeyPin, "'\"`$\\ ;")) {
		return fmt.Errorf("bad public key pin %q", a.KeyPin)
	}
	return nil
}

// invites is the hub's address and how many codes each owner device made.
type invites struct {
	mu   sync.Mutex
	addr *Address
	made map[string][]time.Time // device id → when
}

// SetAddress turns on CreateInvite and the install scripts.
func (h *Hub) SetAddress(a Address) error {
	if err := a.Check(); err != nil {
		return err
	}
	a.URL = strings.TrimRight(a.URL, "/")
	h.inv.mu.Lock()
	h.inv.addr = &a
	h.inv.mu.Unlock()
	return nil
}

func (h *Hub) address() *Address {
	h.inv.mu.Lock()
	defer h.inv.mu.Unlock()
	return h.inv.addr
}

// allow counts a code made by this device, false over the limit.
func (v *invites) allow(dev string, now time.Time) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.made == nil {
		v.made = map[string][]time.Time{}
	}
	kept := v.made[dev][:0]
	for _, t := range v.made[dev] {
		if now.Sub(t) < inviteWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) >= invitesPerDevice {
		v.made[dev] = kept
		return false
	}
	v.made[dev] = append(kept, now)
	return true
}

// createInvite answers CreateInvite; the caller checked the device is an
// owner.
func (h *Hub) createInvite(dev *Device, req *pb.CreateInvite) (*pb.Invite, error) {
	addr := h.address()
	if addr == nil {
		return nil, protocol.Errorf(protocol.CodeUnsupported, "the hub's url is not configured")
	}
	name := strings.TrimSpace(req.GetName())
	if name == "" || len(name) > maxInviteName || strings.ContainsFunc(name, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, protocol.Errorf(protocol.CodeInvalid, "a name of up to %d bytes is needed", maxInviteName)
	}
	var role pb.DeviceRole
	switch req.GetKind() {
	case pb.InviteKind_INVITE_KIND_MACHINE:
		role = pb.DeviceRole_DEVICE_ROLE_MACHINE
	case pb.InviteKind_INVITE_KIND_DEVICE:
		role = pb.DeviceRole_DEVICE_ROLE_OWNER
		if req.GetLimited() {
			role = pb.DeviceRole_DEVICE_ROLE_LIMITED
		}
	default:
		return nil, protocol.Errorf(protocol.CodeInvalid, "kind is machine or device")
	}
	now := h.now()
	if !h.inv.allow(dev.ID, now) {
		return nil, protocol.Errorf(protocol.CodeRateLimited, "too many codes; try again in a few minutes")
	}
	code, err := h.store.CreatePairCode(role, name, InviteTTL)
	if err != nil {
		return nil, err
	}
	h.log.Info("pairing code made in the app", "by", dev.ID, "name", name, "kind", req.GetKind().String())
	// The store dates codes by the wall clock.
	return InviteFor(*addr, role, code, time.Now().Add(InviteTTL)), nil
}

// InviteFor is what goes with a pairing code: the link, the install
// commands and the bonfire kindle command (docs/protocol.md §9.7).
func InviteFor(a Address, role pb.DeviceRole, code string, expires time.Time) *pb.Invite {
	a.URL = strings.TrimRight(a.URL, "/")
	inv := &pb.Invite{Code: code, ExpiresAtMs: expires.UnixMilli()}
	pinArg := ""
	if a.Pin != "" {
		pinArg = " -pin " + a.Pin
	}
	if role == pb.DeviceRole_DEVICE_ROLE_MACHINE {
		inv.Cli = fmt.Sprintf("bonfire kindle%s %s %s", pinArg, a.URL, code)
		inv.InstallSh, inv.InstallPs1 = InstallCommands(a, code)
		return inv
	}
	inv.Cli = fmt.Sprintf("bonfire kindle -device%s %s %s", pinArg, a.URL, code)
	inv.Link = fmt.Sprintf("bonfire://kindle?hub=%s&code=%s", url.QueryEscape(a.URL), code)
	if a.Pin != "" {
		inv.Link += "&pin=" + a.Pin
	}
	return inv
}

// PeekPairCode reports a valid code's role and name without using it up:
// install scripts are downloaded with the code, and only bonfire kindle
// redeems it. ErrBadCode for unknown, used or expired codes.
func (s *Store) PeekPairCode(code string) (pb.DeviceRole, string, error) {
	var role int
	var name string
	var expires int64
	err := s.db.QueryRow(`SELECT role, name, expires_ms FROM pair_codes WHERE code_hash = ?`, hashSecret(code)).Scan(&role, &name, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrBadCode
	}
	if err != nil {
		return 0, "", err
	}
	if time.Now().UnixMilli() > expires {
		return 0, "", ErrBadCode
	}
	return pb.DeviceRole(role), name, nil
}
