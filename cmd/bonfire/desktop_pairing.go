package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"runtime"

	qrcode "github.com/skip2/go-qrcode" // MIT, also used by Firelink invites.

	"github.com/YukiagoTpf/bonfire/internal/daemon"
)

func desktopPairingCmd(args []string, out io.Writer) error {
	if len(args) != 2 {
		return errors.New("usage: bonfire desktop-pairing request <name> | qr <approval link>")
	}
	switch args[0] {
	case "request":
		home, err := daemon.Home()
		if err != nil {
			return err
		}
		result, err := daemon.RequestDesktopPairing(context.Background(), home, args[1], runtime.GOOS)
		if err != nil {
			return err
		}
		return json.NewEncoder(out).Encode(result)
	case "qr":
		link, err := url.Parse(args[1])
		if err != nil || link.Scheme != "bonfire" || link.Host != "approve" || len(args[1]) > 4096 {
			return errors.New("invalid desktop approval link")
		}
		png, err := qrcode.Encode(args[1], qrcode.Medium, 256)
		if err != nil {
			return err
		}
		_, err = fmt.Fprintln(out, base64.StdEncoding.EncodeToString(png))
		return err
	default:
		return errors.New("unknown desktop pairing command")
	}
}
