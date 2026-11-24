package legacymain

import "github.com/YukiagoTpf/bonfire/internal/dist"

// The names dist.go took from sign.go in the same package. sign.go is the
// same on main and here, so these call it.
const (
	SumsFile = dist.SumsFile
	SigFile  = dist.SigFile
)

func VerifySums(sums, sig []byte) error { return dist.VerifySums(sums, sig) }

func ParseSums(sums []byte) (map[string]string, error) { return dist.ParseSums(sums) }
