//go:build !windows

package secret

import "errors"

func seal(b []byte) ([]byte, error) { return b, nil }

func unseal([]byte) ([]byte, error) {
	return nil, errors.New("this file was sealed on Windows and cannot be read here")
}
