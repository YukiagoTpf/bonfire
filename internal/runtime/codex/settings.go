package codex

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/runtime"
)

// Approval policy (AskForApproval) and sandbox policy (SandboxPolicy) as the
// session reports them. The adapter never invents a flag or a policy field:
// a mode is sent as a plain value only where Codex defines one, and anything
// richer is sent back exactly as the session reported it.
//
// Which approval policy and sandbox a new thread gets by default is Codex's
// own decision (config.toml, profiles, requirements). The adapter does not
// assume one; it reports what thread/start or thread/resume returns.

// plainApprovals are the AskForApproval values that are plain strings.
var plainApprovals = []string{"untrusted", "on-request", "never"}

// granularMode is the name reported for the {"granular":{...}} approval policy.
// Its five flags come from the user's config; the adapter only sends back an
// object the session reported.
const granularMode = "granular"

// builtinSandboxModes are the SandboxMode values thread/start and
// thread/resume accept as plain strings.
var builtinSandboxModes = []string{"read-only", "workspace-write", "danger-full-access"}

// builtinProfiles are Codex's built-in permissions profiles for those modes
// (permissionProfile/list on 0.172). Selecting one lets Codex build the policy
// from the user's own config for that mode instead of the adapter guessing.
var builtinProfiles = map[string]string{
	"read-only":          ":read-only",
	"workspace-write":    ":workspace",
	"danger-full-access": ":danger-full-access",
}

// profileModePrefix marks a sandbox mode that is a user-defined permissions
// profile ("permissions:<id>"). Such a profile can carry rules a SandboxPolicy
// cannot express, and overriding sandboxPolicy drops it (activePermissionProfile
// turns null), so the adapter offers no other sandbox mode while one is active.
const profileModePrefix = "permissions:"

// noteApprovalLocked records the session's approval policy. Caller holds r.mu.
func (r *runner) noteApprovalLocked(raw json.RawMessage) {
	mode := approvalModeName(raw)
	if mode == "" {
		return
	}
	r.options.PermissionMode = mode
	if obj, ok := granularObject(raw); ok {
		r.granular = obj
	}
}

// noteSandboxLocked records the session's sandbox policy and permissions
// profile. Caller holds r.mu.
func (r *runner) noteSandboxLocked(policy, profile json.RawMessage) {
	r.profile = userProfileID(profile)
	if r.profile != "" {
		r.options.SandboxMode = profileModePrefix + r.profile
		return
	}
	mode := policyMode(policy)
	if mode == "" {
		return
	}
	r.options.SandboxMode = mode
	if obj := bytes.TrimSpace(policy); len(obj) > 0 && obj[0] == '{' && json.Valid(obj) {
		r.sandboxes[mode] = append(json.RawMessage(nil), obj...)
	}
}

// permCapsLocked recomputes the live permission and sandbox mode lists and
// reports whether they changed. Caller holds r.mu.
func (r *runner) permCapsLocked() bool {
	perm := []string{"untrusted", "on-request"}
	if r.granular != nil {
		perm = append(perm, granularMode)
	}
	perm = append(perm, "never")
	var sandbox []string
	if r.profile != "" {
		sandbox = []string{profileModePrefix + r.profile}
	} else {
		sandbox = append(sandbox, builtinSandboxModes...)
		var extra []string
		for mode := range r.sandboxes {
			if !slices.Contains(builtinSandboxModes, mode) {
				extra = append(extra, mode)
			}
		}
		sort.Strings(extra)
		sandbox = append(sandbox, extra...)
	}
	changed := !slices.Equal(perm, r.caps.PermissionModes) || !slices.Equal(sandbox, r.caps.SandboxModes)
	r.caps.PermissionModes = perm
	r.caps.SandboxModes = sandbox
	return changed
}

// validOpenApproval reports whether mode can be asked for at Open.
func validOpenApproval(mode string) error {
	if mode == "" || mode == granularMode || slices.Contains(plainApprovals, mode) {
		return nil
	}
	return fmt.Errorf("%w: approval policy %q", runtime.ErrInvalidOption, mode)
}

// openApprovalLocked is the approvalPolicy for thread/start or thread/resume,
// or nil to leave the thread's own policy. granular has no plain value; it is
// sent only as an object the session reported. Caller holds r.mu.
func (r *runner) openApprovalLocked(mode string) any {
	switch {
	case slices.Contains(plainApprovals, mode):
		return mode
	case mode == granularMode && r.granular != nil:
		return r.granular
	default:
		return nil
	}
}

// openSandbox is the thread/start or thread/resume field for mode, or "" to
// leave the thread's own sandbox: a mode with no SandboxMode value (an
// external sandbox) cannot be asked for at start.
func openSandbox(mode string) (key string, val string) {
	switch {
	case slices.Contains(builtinSandboxModes, mode):
		return "sandbox", mode
	case strings.HasPrefix(mode, profileModePrefix) && len(mode) > len(profileModePrefix):
		return "permissions", strings.TrimPrefix(mode, profileModePrefix)
	default:
		return "", ""
	}
}

// approvalUpdateLocked is the approvalPolicy for thread/settings/update.
// Caller holds r.mu.
func (r *runner) approvalUpdateLocked(mode string) (any, error) {
	switch {
	case slices.Contains(plainApprovals, mode):
		return mode, nil
	case mode == granularMode && r.granular != nil:
		// Re-selecting granular sends the user's own flags back unchanged.
		return r.granular, nil
	case mode == granularMode:
		return nil, fmt.Errorf("%w: this session never reported its granular approval flags", runtime.ErrInvalidOption)
	default:
		return nil, fmt.Errorf("%w: approval policy %q", runtime.ErrInvalidOption, mode)
	}
}

// sandboxUpdateLocked is the thread/settings/update field that selects mode.
// A mode the session already reported a policy for gets that policy back
// unchanged (its network access, writable roots and tmp settings stay). A
// built-in mode it never reported is selected by its built-in profile, so
// Codex fills it from the user's config. Caller holds r.mu.
func (r *runner) sandboxUpdateLocked(mode string) (string, any, error) {
	if r.profile != "" {
		if mode == profileModePrefix+r.profile {
			return "permissions", r.profile, nil
		}
		return "", nil, fmt.Errorf("%w: sandbox comes from permissions profile %q", runtime.ErrUnsupported, r.profile)
	}
	if obj, ok := r.sandboxes[mode]; ok {
		return "sandboxPolicy", obj, nil
	}
	if prof, ok := builtinProfiles[mode]; ok {
		return "permissions", prof, nil
	}
	return "", nil, fmt.Errorf("%w: sandbox %q", runtime.ErrInvalidOption, mode)
}
