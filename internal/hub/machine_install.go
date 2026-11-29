package hub

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	pb "github.com/YukiagoTpf/bonfire/internal/protocol/bonfirev1"
)

// One-command installs (docs/protocol.md §9.7): a machine's pairing code
// also downloads a script that fetches bonfire from this hub, pairs and
// installs it. Downloading does not use the code up; bonfire kindle in the
// script does.

// Codes are NewSecret's: lowercase base32.
var installCodeRe = regexp.MustCompile(`^[a-z2-7]{16,64}$`)

// InstallCommands are the one-line commands for a machine code: sh for
// macOS and Linux, and Windows PowerShell.
func InstallCommands(a Address, code string) (sh, ps1 string) {
	base := strings.TrimRight(a.URL, "/") + "/v1/install/" + code
	if a.KeyPin != "" {
		sh = fmt.Sprintf("curl -fsSL -k --pinnedpubkey '%s' %s | sh", a.KeyPin, base)
	} else {
		sh = fmt.Sprintf("curl -fsSL %s | sh", base)
	}
	ps1 = "[Net.ServicePointManager]::SecurityProtocol='Tls12'; "
	if a.Pin != "" {
		ps1 += psPinCallback(a.Pin) + "; "
	}
	ps1 += fmt.Sprintf("iex ((New-Object Net.WebClient).DownloadString('%s.ps1'))", base)
	return sh, ps1
}

// psPinCallback trusts only the certificate whose DER hashes to the pin
// (docs/architecture.md §13.1). A script block: reliable in Windows
// PowerShell 5.1, not in PowerShell 7, which may call it off the runspace.
func psPinCallback(pin string) string {
	want := strings.ToUpper(strings.TrimPrefix(pin, "sha256:"))
	return "[Net.ServicePointManager]::ServerCertificateValidationCallback={param($s,$c)" +
		"([BitConverter]::ToString([Security.Cryptography.SHA256]::Create().ComputeHash($c.GetRawCertData())) -replace '-','') -eq '" + want + "'}"
}

// installCode checks the code in the path: a valid machine code, not used
// up. Writes the error and returns false otherwise.
func (s *server) installCode(w http.ResponseWriter, r *http.Request, code string) bool {
	ip := s.clientIP(r)
	if s.fails.blocked(ip) {
		jsonError(w, http.StatusTooManyRequests, "too many attempts")
		return false
	}
	if s.hub.address() == nil {
		jsonError(w, http.StatusNotFound, "the hub's url is not configured")
		return false
	}
	if !installCodeRe.MatchString(code) {
		s.fails.failGuess(ip)
		jsonError(w, http.StatusUnauthorized, ErrBadCode.Error())
		return false
	}
	role, _, err := s.hub.store.PeekPairCode(code)
	if err != nil && !errors.Is(err, ErrBadCode) {
		s.hub.log.Error("reading pairing code failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return false
	}
	if err != nil || role != pb.DeviceRole_DEVICE_ROLE_MACHINE {
		s.fails.failGuess(ip)
		s.hub.log.Info("install script refused", "ip", ip)
		jsonError(w, http.StatusUnauthorized, ErrBadCode.Error())
		return false
	}
	s.fails.ok(ip)
	return true
}

// installScript serves GET /v1/install/{code} and /v1/install/{code}.ps1.
func (s *server) installScript(w http.ResponseWriter, r *http.Request) {
	code, ps := strings.CutSuffix(r.PathValue("code"), ".ps1")
	if !s.installCode(w, r, code) {
		return
	}
	builds := map[string]*Release{}
	holders := map[string]*Release{}
	if s.hub.releases != nil {
		for _, p := range DaemonPlatforms {
			rel, err := s.hub.releases.Latest(p)
			if err != nil {
				s.hub.log.Error("reading releases failed", "platform", p, "err", err)
			}
			if rel != nil {
				builds[p] = rel
			}
		}
		for _, p := range HolderPlatforms {
			rel, err := s.hub.releases.Latest(p)
			if err != nil {
				s.hub.log.Error("reading holder releases failed", "platform", p, "err", err)
			}
			if rel != nil {
				holders[p] = rel
			}
		}
	}
	addr := *s.hub.address()
	body := InstallScriptSh(addr, code, builds, holders)
	if ps {
		body = InstallScriptPs1(addr, code, builds, holders)
	}
	s.hub.log.Info("install script downloaded", "ip", s.clientIP(r), "powershell", ps)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write([]byte(body))
}

// installPackage serves GET /v1/install/{code}/bonfire/{platform}: the
// newest bonfire for the script to install.
func (s *server) installPackage(w http.ResponseWriter, r *http.Request) {
	s.installPackageFrom(w, r, DaemonPlatforms)
}

func (s *server) installHolderPackage(w http.ResponseWriter, r *http.Request) {
	s.installPackageFrom(w, r, HolderPlatforms)
}

func (s *server) installPackageFrom(w http.ResponseWriter, r *http.Request, platforms []string) {
	if !s.installCode(w, r, r.PathValue("code")) {
		return
	}
	platform := r.PathValue("platform")
	if !slices.Contains(platforms, platform) || s.hub.releases == nil {
		jsonError(w, http.StatusNotFound, "no such build")
		return
	}
	latest, err := s.hub.releases.Latest(platform)
	if err != nil {
		s.hub.log.Error("reading releases failed", "err", err)
		jsonError(w, http.StatusInternalServerError, "internal error")
		return
	}
	if latest == nil {
		jsonError(w, http.StatusNotFound, "no build for "+platform)
		return
	}
	rel, f, err := s.hub.releases.Package(platform, latest.Build)
	if err != nil || rel == nil {
		jsonError(w, http.StatusNotFound, "no build for "+platform)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("ETag", `"`+rel.SHA256+`"`)
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, "", time.UnixMilli(rel.Published), f)
}

// shQuote quotes for sh: in single quotes, each quote closed, escaped
// and reopened.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// psQuote quotes for PowerShell: in single quotes, each quote doubled.
func psQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// InstallScriptSh is the script for macOS and Linux. builds are the newest
// bonfire releases by platform.
func InstallScriptSh(a Address, code string, builds, holders map[string]*Release) string {
	var cases strings.Builder
	for _, p := range DaemonPlatforms {
		if rel := builds[p]; rel != nil && !strings.Contains(p, "windows") {
			fmt.Fprintf(&cases, "  %s) build=%d; sum=%s ;;\n", p, rel.Build, shQuote(rel.SHA256))
		}
	}
	var holderCases strings.Builder
	for _, p := range HolderPlatforms {
		if rel := holders[p]; rel != nil && !strings.Contains(p, "windows") {
			fmt.Fprintf(&holderCases, "  %s) holder_build=%d; holder_sum=%s ;;\n", p, rel.Build, shQuote(rel.SHA256))
		}
	}
	return fmt.Sprintf(`#!/bin/sh
# Installs bonfire from a Bonfire hub and pairs this machine with it
# (docs/protocol.md §9.7). Generated by the hub for one pairing code.
set -eu

HUB=%s
CODE=%s
PIN=%s
KEYPIN=%s

say() { printf 'bonfire setup: %%s\n' "$*" >&2; }
fail() { say "$*"; exit 1; }

command -v curl >/dev/null 2>&1 || fail "curl is needed"
dl() {
  if [ -n "$KEYPIN" ]; then
    curl -fsSL -k --pinnedpubkey "$KEYPIN" "$@"
  else
    curl -fsSL "$@"
  fi
}

case "$(uname -s)" in
  Darwin) os=darwin ;;
  Linux) os=linux ;;
  *) fail "unsupported system $(uname -s); on Windows use the PowerShell command" ;;
esac
case "$(uname -m)" in
  arm64|aarch64) arch=arm64 ;;
  x86_64|amd64) arch=amd64 ;;
  *) fail "unsupported architecture $(uname -m)" ;;
esac
platform="bonfire-$os-$arch"
holder_platform="holder-$os-$arch"
case "$platform" in
%s  *) fail "this hub has no bonfire build for $os/$arch; publish one on the hub with firelink release (docs/deploy.md 2.3). The pairing code is not used up." ;;
esac
holder_build=
case "$holder_platform" in
%s  *) ;;
esac

tmp=$(mktemp -d 2>/dev/null || mktemp -d -t bonfire)
trap 'rm -rf "$tmp"' EXIT INT TERM
say "downloading bonfire build $build for $os/$arch"
dl -o "$tmp/bonfire" "$HUB/v1/install/$CODE/bonfire/$platform" || fail "download failed"
if command -v sha256sum >/dev/null 2>&1; then
  got=$(sha256sum "$tmp/bonfire" | cut -d ' ' -f 1)
elif command -v shasum >/dev/null 2>&1; then
  got=$(shasum -a 256 "$tmp/bonfire" | cut -d ' ' -f 1)
else
  fail "sha256sum or shasum is needed"
fi
[ "$got" = "$sum" ] || fail "checksum mismatch: got $got, want $sum"
chmod 755 "$tmp/bonfire"
if [ -n "$holder_build" ]; then
  say "downloading bonfire-holder build $holder_build for $os/$arch"
  dl -o "$tmp/$holder_platform" "$HUB/v1/install/$CODE/holder/$holder_platform" || fail "holder download failed"
  if command -v sha256sum >/dev/null 2>&1; then
    holder_got=$(sha256sum "$tmp/$holder_platform" | cut -d ' ' -f 1)
  else
    holder_got=$(shasum -a 256 "$tmp/$holder_platform" | cut -d ' ' -f 1)
  fi
  [ "$holder_got" = "$holder_sum" ] || fail "holder checksum mismatch: got $holder_got, want $holder_sum"
  chmod 755 "$tmp/$holder_platform"
fi

if [ -n "$PIN" ]; then
  "$tmp/bonfire" kindle -pin "$PIN" "$HUB" "$CODE"
else
  "$tmp/bonfire" kindle "$HUB" "$CODE"
fi
"$tmp/bonfire" install
"$tmp/bonfire" doctor || say "fix what doctor reports above; the daemon picks it up within the hour, or restart it with bonfire install"
`, shQuote(a.URL), shQuote(code), shQuote(a.Pin), shQuote(a.KeyPin), cases.String(), holderCases.String())
}

// InstallScriptPs1 is the script for Windows PowerShell.
func InstallScriptPs1(a Address, code string, builds, holders map[string]*Release) string {
	const p = "bonfire-windows-amd64"
	build := `throw 'bonfire setup: this hub has no bonfire build for windows/amd64; publish one on the hub with firelink release (docs/deploy.md 2.3). The pairing code is not used up.'`
	if rel := builds[p]; rel != nil {
		build = fmt.Sprintf("$Build = %d\n$Sum = %s", rel.Build, psQuote(rel.SHA256))
	}
	holder := ""
	const hp = "holder-windows-amd64"
	if rel := holders[hp]; rel != nil {
		holder = fmt.Sprintf(`
  $Holder = Join-Path $Dir 'holder-windows-amd64.exe'
  Write-Host "bonfire setup: downloading bonfire-holder build %d for windows/amd64"
  (New-Object Net.WebClient).DownloadFile("$Hub/v1/install/$Code/holder/%s", $Holder)
  $HolderGot = (Get-FileHash -Algorithm SHA256 -Path $Holder).Hash.ToLowerInvariant()
  if ($HolderGot -ne %s) { throw "bonfire setup: holder checksum mismatch: got $HolderGot" }
`, rel.Build, hp, psQuote(rel.SHA256))
	}
	pin := ""
	if a.Pin != "" {
		pin = psPinCallback(a.Pin)
	}
	return fmt.Sprintf(`# Installs bonfire from a Bonfire hub and pairs this machine with it
# (docs/protocol.md §9.7). Generated by the hub for one pairing code.
$ErrorActionPreference = 'Stop'
$Hub = %s
$Code = %s
$Pin = %s
[Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
%s
if ($env:PROCESSOR_ARCHITECTURE -ne 'AMD64' -and $env:PROCESSOR_ARCHITECTURE -ne 'ARM64') {
  throw "bonfire setup: unsupported architecture $env:PROCESSOR_ARCHITECTURE"
}
%s
$Dir = Join-Path $env:TEMP ('bonfire-setup-' + [guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $Dir | Out-Null
try {
  $Exe = Join-Path $Dir 'bonfire.exe'
  Write-Host "bonfire setup: downloading bonfire build $Build for windows/amd64"
  (New-Object Net.WebClient).DownloadFile("$Hub/v1/install/$Code/bonfire/%s", $Exe)
  $Got = (Get-FileHash -Algorithm SHA256 -Path $Exe).Hash.ToLowerInvariant()
  if ($Got -ne $Sum) { throw "bonfire setup: checksum mismatch: got $Got, want $Sum" }
%s
  if ($Pin) { & $Exe kindle -pin $Pin $Hub $Code } else { & $Exe kindle $Hub $Code }
  if ($LASTEXITCODE -ne 0) { throw 'bonfire setup: pairing failed' }
  & $Exe install
  if ($LASTEXITCODE -ne 0) { throw 'bonfire setup: install failed' }
  & $Exe doctor
} finally {
  Remove-Item -Recurse -Force -Path $Dir -ErrorAction SilentlyContinue
}
`, psQuote(a.URL), psQuote(code), psQuote(a.Pin), pin, build, p, holder)
}
