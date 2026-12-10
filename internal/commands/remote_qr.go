package commands

import (
	"encoding/json"
	"io"
	"strings"

	"rsc.io/qr"
)

// pairingCode is what a client reads to pair: the Remote's address and the
// token made for it, as one JSON object. The first field says what the
// object is, so a client can tell it from any other code it is shown.
func pairingCode(address, token string) string {
	code, _ := json.Marshal(struct {
		Kind    int    `json:"devmachine-remote"`
		Address string `json:"address"`
		Token   string `json:"token"`
	}{1, address, token})
	return string(code)
}

// The margin a reader needs around a code to find it, in modules.
const qrMargin = 3

// writeQR draws text as a QR code, two modules to a line of text. It sets
// its own colours, black on white, so the code reads the right way round on
// a dark terminal as well as a light one.
func writeQR(w io.Writer, text string) error {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return err
	}
	size := code.Size + 2*qrMargin
	dark := func(x, y int) bool {
		return code.Black(x-qrMargin, y-qrMargin)
	}
	var b strings.Builder
	for y := 0; y < size; y += 2 {
		b.WriteString("\x1b[30;107m")
		for x := 0; x < size; x++ {
			top, bottom := dark(x, y), y+1 < size && dark(x, y+1)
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
	_, err = io.WriteString(w, b.String())
	return err
}
