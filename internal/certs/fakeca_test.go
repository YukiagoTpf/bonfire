package certs

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeCA is a small ACME server (RFC 8555) for tests: enough for lego to
// register, order, answer a challenge and download the certificate. Like
// a CA, it checks http-01 and tls-alpn-01 by connecting to the hub; the
// connection goes to httpAddr and alpnAddr on this machine, whatever the
// identifier. It doesn't check signatures.
type fakeCA struct {
	t   *testing.T
	srv *httptest.Server
	key *ecdsa.PrivateKey
	ca  *x509.Certificate

	httpAddr, alpnAddr string

	mu     sync.Mutex
	thumb  string // the account key's JWK thumbprint
	nonce  int
	orders []*fakeOrder
	authz  map[string]*fakeAuthz
}

type fakeIdentifier struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type fakeOrder struct {
	id          int
	Identifiers []fakeIdentifier
	Profile     string
	Status      string
	authz       []string
	// Solved is the challenge type each identifier was proved with.
	Solved []string
	CSR    *x509.CertificateRequest
	Cert   *x509.Certificate
	chain  []byte
}

type fakeAuthz struct {
	order  *fakeOrder
	ident  fakeIdentifier
	token  string
	status string
}

func newFakeCA(t *testing.T) *fakeCA {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Fake ACME CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(der)
	f := &fakeCA{t: t, key: key, ca: ca, authz: map[string]*fakeAuthz{}}
	f.srv = httptest.NewTLSServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	// lego wants HTTPS, and takes the roots it trusts from here.
	roots := filepath.Join(t.TempDir(), "fake-ca-roots.pem")
	if err := os.WriteFile(roots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LEGO_CA_CERTIFICATES", roots)
	return f
}

func (f *fakeCA) dir() string { return f.srv.URL + "/dir" }

func (f *fakeCA) ordered() []*fakeOrder {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.orders)
}

func (f *fakeCA) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.nonce++
	w.Header().Set("Replay-Nonce", fmt.Sprintf("nonce-%d", f.nonce))
	f.mu.Unlock()
	if r.URL.Path == "/dir" {
		u := f.srv.URL
		writeJSON(w, http.StatusOK, map[string]any{
			"newNonce": u + "/nonce", "newAccount": u + "/account", "newOrder": u + "/order",
			"revokeCert": u + "/revoke", "keyChange": u + "/key-change",
			"meta": map[string]any{"profiles": map[string]string{"classic": "", "shortlived": ""}},
		})
		return
	}
	if r.URL.Path == "/nonce" {
		w.WriteHeader(http.StatusOK)
		return
	}
	var jws struct{ Protected, Payload string }
	if err := json.NewDecoder(r.Body).Decode(&jws); err != nil {
		problem(w, http.StatusBadRequest, "malformed", err.Error())
		return
	}
	payload, _ := base64.RawURLEncoding.DecodeString(jws.Payload)
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")

	f.mu.Lock()
	defer f.mu.Unlock()
	switch parts[0] {
	case "account":
		prot, _ := base64.RawURLEncoding.DecodeString(jws.Protected)
		var h struct {
			JWK struct{ Crv, Kty, X, Y string }
		}
		json.Unmarshal(prot, &h)
		if h.JWK.Kty != "" {
			canon := fmt.Sprintf(`{"crv":%q,"kty":%q,"x":%q,"y":%q}`, h.JWK.Crv, h.JWK.Kty, h.JWK.X, h.JWK.Y)
			sum := sha256.Sum256([]byte(canon))
			f.thumb = base64.RawURLEncoding.EncodeToString(sum[:])
		}
		w.Header().Set("Location", f.srv.URL+"/account/1")
		writeJSON(w, http.StatusCreated, map[string]any{"status": "valid"})
	case "order":
		if len(parts) == 2 { // POST-as-GET
			o := f.orderAt(parts[1])
			if o == nil {
				problem(w, http.StatusNotFound, "malformed", "no such order")
				return
			}
			writeJSON(w, http.StatusOK, f.orderJSON(o))
			return
		}
		var req struct {
			Identifiers []fakeIdentifier
			Profile     string
		}
		json.Unmarshal(payload, &req)
		o := &fakeOrder{id: len(f.orders) + 1, Identifiers: req.Identifiers, Profile: req.Profile, Status: "pending"}
		o.Solved = make([]string, len(req.Identifiers))
		for i, id := range req.Identifiers {
			name := fmt.Sprintf("%d-%d", o.id, i)
			tok := make([]byte, 16)
			rand.Read(tok)
			f.authz[name] = &fakeAuthz{order: o, ident: id, token: base64.RawURLEncoding.EncodeToString(tok), status: "pending"}
			o.authz = append(o.authz, name)
		}
		f.orders = append(f.orders, o)
		w.Header().Set("Location", fmt.Sprintf("%s/order/%d", f.srv.URL, o.id))
		writeJSON(w, http.StatusCreated, f.orderJSON(o))
	case "authz":
		az := f.authz[parts[1]]
		writeJSON(w, http.StatusOK, f.authzJSON(parts[1], az))
	case "chall":
		name, typ := parts[1], parts[2]
		az := f.authz[name]
		ch := map[string]any{"type": typ, "url": f.challURL(name, typ), "token": az.token}
		if err := f.check(az, typ); err != nil {
			az.status = "invalid"
			ch["status"] = "invalid"
			ch["error"] = map[string]any{"type": "urn:ietf:params:acme:error:unauthorized", "detail": err.Error()}
		} else {
			az.status = "valid"
			ch["status"] = "valid"
			idx := slices.Index(az.order.authz, name)
			az.order.Solved[idx] = typ
		}
		writeJSON(w, http.StatusOK, ch)
	case "finalize":
		o := f.orderAt(parts[1])
		var req struct{ CSR string }
		json.Unmarshal(payload, &req)
		der, _ := base64.RawURLEncoding.DecodeString(req.CSR)
		csr, err := x509.ParseCertificateRequest(der)
		if err != nil {
			problem(w, http.StatusBadRequest, "badCSR", err.Error())
			return
		}
		if err := f.issue(o, csr); err != nil {
			problem(w, http.StatusBadRequest, "badCSR", err.Error())
			return
		}
		writeJSON(w, http.StatusOK, f.orderJSON(o))
	case "cert":
		o := f.orderAt(parts[1])
		w.Header().Set("Content-Type", "application/pem-certificate-chain")
		w.Write(o.chain)
	default:
		problem(w, http.StatusNotFound, "malformed", "no "+r.URL.Path)
	}
}

func (f *fakeCA) orderAt(id string) *fakeOrder {
	for _, o := range f.orders {
		if fmt.Sprint(o.id) == id {
			return o
		}
	}
	return nil
}

func (f *fakeCA) orderJSON(o *fakeOrder) map[string]any {
	urls := make([]string, len(o.authz))
	for i, a := range o.authz {
		urls[i] = f.srv.URL + "/authz/" + a
	}
	j := map[string]any{
		"status": o.Status, "identifiers": o.Identifiers, "authorizations": urls,
		"finalize": fmt.Sprintf("%s/finalize/%d", f.srv.URL, o.id),
	}
	if o.Profile != "" {
		j["profile"] = o.Profile
	}
	if o.Status == "valid" {
		j["certificate"] = fmt.Sprintf("%s/cert/%d", f.srv.URL, o.id)
	}
	return j
}

func (f *fakeCA) challURL(name, typ string) string { return f.srv.URL + "/chall/" + name + "/" + typ }

// authzJSON offers what Let's Encrypt does: no dns-01 for an IP address.
func (f *fakeCA) authzJSON(name string, az *fakeAuthz) map[string]any {
	types := []string{"http-01", "tls-alpn-01", "dns-01"}
	if az.ident.Type == "ip" {
		types = types[:2]
	}
	var chs []map[string]any
	for _, typ := range types {
		chs = append(chs, map[string]any{"type": typ, "url": f.challURL(name, typ), "token": az.token, "status": "pending"})
	}
	return map[string]any{"status": az.status, "identifier": az.ident, "challenges": chs}
}

// check proves the identifier the way a CA does (RFC 8555 §8.3, RFC 8737,
// RFC 8738).
func (f *fakeCA) check(az *fakeAuthz, typ string) error {
	keyAuth := az.token + "." + f.thumb
	host := az.ident.Value
	switch typ {
	case "http-01":
		req, _ := http.NewRequest("GET", "http://"+f.httpAddr+"/.well-known/acme-challenge/"+az.token, nil)
		req.Host = host
		if strings.Contains(host, ":") {
			req.Host = "[" + host + "]"
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if string(bytes.TrimSpace(b)) != keyAuth {
			return fmt.Errorf("http-01: got %q", b)
		}
		return nil
	case "tls-alpn-01":
		sni := host
		if ip := net.ParseIP(host); ip != nil {
			sni = reverseName(ip)
		}
		c, err := tls.Dial("tcp", f.alpnAddr, &tls.Config{NextProtos: []string{"acme-tls/1"}, ServerName: sni, InsecureSkipVerify: true})
		if err != nil {
			return err
		}
		defer c.Close()
		st := c.ConnectionState()
		if st.NegotiatedProtocol != "acme-tls/1" {
			return fmt.Errorf("tls-alpn-01: protocol %q", st.NegotiatedProtocol)
		}
		leaf := st.PeerCertificates[0]
		if err := leaf.VerifyHostname(host); err != nil {
			return err
		}
		want := sha256.Sum256([]byte(keyAuth))
		for _, ext := range leaf.Extensions {
			if ext.Id.Equal(asn1.ObjectIdentifier{1, 3, 6, 1, 5, 5, 7, 1, 31}) {
				var got []byte
				if _, err := asn1.Unmarshal(ext.Value, &got); err == nil && bytes.Equal(got, want[:]) {
					return nil
				}
			}
		}
		return fmt.Errorf("tls-alpn-01: no acmeIdentifier for the key authorization")
	}
	return fmt.Errorf("%s isn't something this CA checks", typ)
}

// reverseName is an IP address's name for tls-alpn-01 (RFC 8738 §6).
func reverseName(ip net.IP) string {
	if v4 := ip.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.%d.in-addr.arpa", v4[3], v4[2], v4[1], v4[0])
	}
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := len(ip) - 1; i >= 0; i-- {
		b.WriteByte(hex[ip[i]&0xf])
		b.WriteByte('.')
		b.WriteByte(hex[ip[i]>>4])
		b.WriteByte('.')
	}
	return b.String() + "ip6.arpa"
}

// issue signs the order's certificate: 160 hours for the shortlived
// profile, 90 days otherwise, as Let's Encrypt does.
func (f *fakeCA) issue(o *fakeOrder, csr *x509.CertificateRequest) error {
	for _, name := range o.authz {
		if f.authz[name].status != "valid" {
			return fmt.Errorf("%s isn't proved", f.authz[name].ident.Value)
		}
	}
	life := 90 * 24 * time.Hour
	if o.Profile == "shortlived" {
		life = 160 * time.Hour
	}
	now := time.Now().Truncate(time.Second)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(int64(100 + o.id)), Subject: csr.Subject,
		DNSNames: csr.DNSNames, IPAddresses: csr.IPAddresses,
		NotBefore: now, NotAfter: now.Add(life),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, f.ca, csr.PublicKey, f.key)
	if err != nil {
		return err
	}
	o.CSR = csr
	o.Cert, _ = x509.ParseCertificate(der)
	o.chain = append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: f.ca.Raw})...)
	o.Status = "valid"
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func problem(w http.ResponseWriter, status int, typ, detail string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"type": "urn:ietf:params:acme:error:" + typ, "detail": detail})
}

// freeAddr is a loopback address with a port nothing listens on.
func freeAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().String()
}
