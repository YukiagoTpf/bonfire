package main

import (
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// qrText draws a QR code with half blocks, two modules per character
// row, black on white whatever the terminal's colours.
func qrText(s string) (string, error) {
	q, err := qrcode.New(s, qrcode.Medium)
	if err != nil {
		return "", err
	}
	bm := q.Bitmap() // includes the quiet zone
	var b strings.Builder
	for y := 0; y < len(bm); y += 2 {
		b.WriteString("  \x1b[30;47m")
		for x := range bm[y] {
			top := bm[y][x]
			bottom := y+1 < len(bm) && bm[y+1][x]
			switch {
			case top && bottom:
				b.WriteString("█")
			case top:
				b.WriteString("▀")
			case bottom:
				b.WriteString("▄")
			default:
				b.WriteString(" ")
			}
		}
		b.WriteString("\x1b[0m\n")
	}
	return b.String(), nil
}
