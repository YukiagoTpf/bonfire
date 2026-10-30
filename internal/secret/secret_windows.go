//go:build windows

package secret

import (
	"encoding/base64"
	"unsafe"

	"golang.org/x/sys/windows"
)

var entropy = []byte("bonfire")

// seal encrypts b for the current Windows user (DPAPI).
func seal(b []byte) ([]byte, error) {
	out, err := crypt(b, true)
	if err != nil {
		return nil, err
	}
	enc := base64.StdEncoding.EncodeToString(out)
	return append(append([]byte(nil), prefix...), enc+"\n"...), nil
}

func unseal(b []byte) ([]byte, error) {
	raw, err := base64.StdEncoding.DecodeString(string(b))
	if err != nil {
		return nil, err
	}
	return crypt(raw, false)
}

func crypt(b []byte, protect bool) ([]byte, error) {
	if len(b) == 0 {
		return nil, nil
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	ent := windows.DataBlob{Size: uint32(len(entropy)), Data: &entropy[0]}
	var out windows.DataBlob
	var err error
	if protect {
		err = windows.CryptProtectData(&in, nil, &ent, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	} else {
		err = windows.CryptUnprotectData(&in, nil, &ent, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out)
	}
	if err != nil {
		return nil, err
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte(nil), unsafe.Slice(out.Data, out.Size)...), nil
}
