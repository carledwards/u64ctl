package ops

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/carledwards/u64ctl/u64"
)

func TestReadVideo(t *testing.T) {
	n := 40 * 25
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("address") {
		case "0x0400": // screen codes
			w.Write(bytes.Repeat([]byte{0x01}, n)) // 'A'
		case "0xd800": // color RAM — high nibble set to exercise masking
			w.Write(bytes.Repeat([]byte{0x1e}, n)) // -> 0x0e after mask
		case "0xd000": // VIC regs $D000-$D02E (47 bytes)
			regs := make([]byte, 0x2F)
			regs[0x11] = 0x40 // ECM on
			regs[0x20] = 0x0e // border
			regs[0x21] = 0x06 // bg0
			regs[0x22] = 0x05 // bg1
			regs[0x23] = 0x0d // bg2
			regs[0x24] = 0x04 // bg3
			w.Write(regs)
		default:
			http.Error(w, "unexpected address "+r.URL.RawQuery, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := u64.New(strings.TrimPrefix(srv.URL, "http://"), "")
	v, err := ReadVideo(c)
	if err != nil {
		t.Fatalf("ReadVideo: %v", err)
	}
	if v.Cols != 40 || v.Rows != 25 {
		t.Errorf("dims = %dx%d, want 40x25", v.Cols, v.Rows)
	}
	if len(v.Codes) != n || len(v.Colors) != n {
		t.Fatalf("len codes %d colors %d, want %d", len(v.Codes), len(v.Colors), n)
	}
	if v.Codes[0] != 0x01 {
		t.Errorf("codes[0] = %#02x, want 0x01", v.Codes[0])
	}
	if v.Colors[0] != 0x0e {
		t.Errorf("colors[0] = %#02x, want 0x0e (nibble-masked)", v.Colors[0])
	}
	if v.Border != 0x0e || v.Background != 0x06 {
		t.Errorf("border/bg = %#x/%#x, want 0xe/0x6", v.Border, v.Background)
	}
	if !v.ECM {
		t.Error("ECM should be detected ($D011 bit 6 set)")
	}
	if v.Backgrounds != [4]byte{0x06, 0x05, 0x0d, 0x04} {
		t.Errorf("backgrounds = %v, want [6 5 13 4]", v.Backgrounds)
	}
}
