// Command releasekey makes the release signing key and signs dist
// directories with it (docs/deploy.md §8). `make dist` runs `sign`.
//
//	go run ./tools/releasekey keygen <private key path>
//	go run ./tools/releasekey sign <private key path> <dist directory>
//	go run ./tools/releasekey verify <dist directory>
//	go run ./tools/releasekey public-keys
package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/YukiagoTpf/bonfire/internal/dist"
)

const usage = `usage:
  releasekey keygen <private key path>          make a key pair; prints the public key
  releasekey sign <private key path> <dist dir> write SHA256SUMS.sig
  releasekey verify <dist dir>                  check SHA256SUMS.sig and the files
  releasekey public-keys                        print the trusted public keys, comma-separated
`

func main() {
	var err error
	switch {
	case len(os.Args) == 3 && os.Args[1] == "keygen":
		err = keygen(os.Args[2])
	case len(os.Args) == 4 && os.Args[1] == "sign":
		err = sign(os.Args[2], os.Args[3])
	case len(os.Args) == 3 && os.Args[1] == "verify":
		err = verify(os.Args[2])
	case len(os.Args) == 2 && os.Args[1] == "public-keys":
		err = publicKeys()
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "releasekey:", err)
		os.Exit(1)
	}
}

func publicKeys() error {
	keys, err := dist.PublicKeys()
	if err != nil {
		return err
	}
	encoded := make([]string, len(keys))
	for i, key := range keys {
		encoded[i] = dist.EncodePublicKey(key)
	}
	fmt.Println(strings.Join(encoded, ","))
	return nil
}

// keygen writes a new private key, readable by its owner only, and prints
// the public key. It never overwrites a key.
func keygen(path string) error {
	pub, priv, err := dist.GenerateKey()
	if err != nil {
		return err
	}
	b, err := dist.MarshalPrivateKey(priv)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		return fmt.Errorf("%s exists; not overwriting a key", path)
	}
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(path)
		return err
	}
	fmt.Println(dist.EncodePublicKey(pub))
	return nil
}

func sign(keyPath, dir string) error {
	b, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	key, err := dist.ParsePrivateKey(b)
	if err != nil {
		return fmt.Errorf("%s: %w", keyPath, err)
	}
	// A signature the programs do not trust is no use: they would refuse
	// the release.
	if pub := key.Public().(ed25519.PublicKey); !dist.Trusted(pub) {
		return fmt.Errorf("the programs this builds do not trust that key; build with RELEASE_PUBKEYS=%s (docs/deploy.md §8)", dist.EncodePublicKey(pub))
	}
	if err := dist.Sign(dir, key); err != nil {
		return err
	}
	fmt.Printf("signed %s\n", filepath.Join(dir, dist.SigFile))
	return nil
}

func verify(dir string) error {
	m, builds, err := dist.Read(dir)
	if err != nil {
		return err
	}
	fmt.Printf("%s: build %d (%s), %d bonfire builds, signed by a trusted key\n", dir, m.Build, m.Version, len(builds))
	return nil
}
