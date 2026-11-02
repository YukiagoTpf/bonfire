// Package certpin lets clients trust a hub's self-signed certificate by its
// fingerprint, which comes with the pairing code (docs/architecture.md
// §13.1). A hub in a private network needs no domain or public CA then.
package certpin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
)

const prefix = "sha256:"

// Of is a certificate's pin: "sha256:" and the hex SHA-256 of its DER bytes.
func Of(der []byte) string {
	sum := sha256.Sum256(der)
	return prefix + hex.EncodeToString(sum[:])
}

// Valid reports whether s looks like a pin.
func Valid(s string) bool {
	h, ok := strings.CutPrefix(s, prefix)
	if !ok || len(h) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(h)
	return err == nil
}

var errMismatch = errors.New("the hub's certificate is not the one it was paired with")

// TLSConfig trusts only the certificate with this pin, in place of the
// system's roots; nil for no pin.
func TLSConfig(pin string) *tls.Config {
	if pin == "" {
		return nil
	}
	return &tls.Config{
		// The usual chain check cannot pass for a self-signed certificate;
		// VerifyConnection checks the pin instead, on every connection.
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 || Of(cs.PeerCertificates[0].Raw) != pin {
				return errMismatch
			}
			return nil
		},
	}
}

// Client is an HTTP client for a hub with this pin: http.DefaultClient
// without one.
func Client(pin string) *http.Client {
	if pin == "" {
		return http.DefaultClient
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = TLSConfig(pin)
	return &http.Client{Transport: t}
}
