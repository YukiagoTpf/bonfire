package main

import (
	"context"

	"github.com/YukiagoTpf/bonfire/internal/certs"
)

// issueIPCert gets the hub's first Let's Encrypt certificate for its IP
// address, as root, so setup knows port 80 or 443 is reachable before it
// settles on it. The hub renews it later with the same account and files.
func issueIPCert(ctx context.Context, r ipCertRequest) error {
	a := &certs.ACME{
		Domains: []string{r.IP}, Email: r.Email, CA: r.CA, Dir: r.Dir,
		Challenge: r.Challenge, Profile: certs.ShortLived,
	}
	return a.Ensure(ctx)
}
