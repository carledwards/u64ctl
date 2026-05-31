package ops

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/carledwards/u64ctl/u64"
)

// TestReadTextFrameMulticolor checks multicolor character mode decoding: a cell
// whose color-RAM nibble has bit 3 set is drawn as 4 two-bit pixels (each 2
// hi-res wide) from $D021/$D022/$D023/(colorRAM&7); a cell with bit 3 clear
// stays hi-res in the low 3 color bits.
func TestReadTextFrameMulticolor(t *testing.T) {
	// $D018 = 0x10: screen base $0400, char base $0000 (live RAM, not ROM).
	regs := make([]byte, 0x2F)
	regs[0x16] = 0x10 // MCM on
	regs[0x18] = 0x10 // screen $0400, chars $0000
	regs[0x21] = 0x00 // bg0 = black (0)
	regs[0x22] = 0x01 // $D022 = white (1)
	regs[0x23] = 0x02 // $D023 = red (2)

	chars := make([]byte, 2048)
	chars[0] = 0x1B // glyph 0, row 0: pairs 00 01 10 11
	chars[8] = 0x80 // glyph 1, row 0: top bit set (hi-res)

	codes := make([]byte, 1000) // cell0 = glyph 0, cell1 = glyph 1
	codes[1] = 0x01
	colors := make([]byte, 1000)
	colors[0] = 0x0F // multicolor cell, cellColor = 7
	colors[1] = 0x05 // hi-res cell, fg = 5

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("address") {
		case "0xd000":
			w.Write(regs)
		case "0xdd00":
			w.Write([]byte{0x03}) // VIC bank 0
		case "0x0400":
			w.Write(codes)
		case "0xd800":
			w.Write(colors)
		case "0x0000":
			w.Write(chars)
		default:
			http.Error(w, "unexpected "+r.URL.RawQuery, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := u64.New(strings.TrimPrefix(srv.URL, "http://"), "")
	f, err := ReadTextFrame(c)
	if err != nil {
		t.Fatalf("ReadTextFrame: %v", err)
	}

	// Display window starts at (BorderLeft, BorderTop) inside the bordered frame.
	origin := BorderTop*FrameW + BorderLeft
	// Cell 0, row 0: [bg0,bg0, $D022,$D022, $D023,$D023, cell,cell] = 0,0,1,1,2,2,7,7
	want := []byte{0, 0, 1, 1, 2, 2, 7, 7}
	for col, exp := range want {
		if got := f.Pixels[origin+col]; got != exp {
			t.Errorf("multicolor cell px[%d] = %d, want %d", col, got, exp)
		}
	}
	// Cell 1 (x 8..15), row 0: first pixel fg=5, rest bg0=0.
	if got := f.Pixels[origin+8]; got != 5 {
		t.Errorf("hi-res cell px[8] = %d, want 5 (fg)", got)
	}
	for col := 9; col < 16; col++ {
		if got := f.Pixels[origin+col]; got != 0 {
			t.Errorf("hi-res cell px[%d] = %d, want 0 (bg)", col, got)
		}
	}
	// The border around the window carries the $D020 color (regs[0x20]=0 here).
	if got := f.Pixels[0]; got != 0 {
		t.Errorf("top-left border px = %d, want 0 (border)", got)
	}
	if len(f.Pixels) != FrameW*FrameH {
		t.Errorf("frame is %d px, want %d (%dx%d)", len(f.Pixels), FrameW*FrameH, FrameW, FrameH)
	}
}

// TestReadBitmapFrame checks hi-res bitmap mode: $D011 bit5 set routes to the
// bitmap renderer; the screen-matrix nibbles give per-cell fg (set bits) / bg
// (clear bits), pixels from the 8KB bitmap at $2000.
func TestReadBitmapFrame(t *testing.T) {
	regs := make([]byte, 0x2F)
	regs[0x11] = 0x20 // BMM (bitmap mode)
	regs[0x16] = 0x00 // hi-res (MCM off)
	regs[0x18] = 0x18 // screen $0400, bitmap base bit3 set -> $2000

	matrix := make([]byte, 1000)
	matrix[0] = 0x1A // cell 0: fg = 1, bg = $A
	bitmap := make([]byte, 8000)
	bitmap[0] = 0x81 // row 0: 1000 0001 -> fg, bg*6, fg

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("address") {
		case "0xd000":
			w.Write(regs)
		case "0xdd00":
			w.Write([]byte{0x03}) // VIC bank 0
		case "0x0400":
			w.Write(matrix)
		case "0x2000":
			w.Write(bitmap)
		default:
			http.Error(w, "unexpected "+r.URL.RawQuery, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := u64.New(strings.TrimPrefix(srv.URL, "http://"), "")
	f, err := ReadTextFrame(c)
	if err != nil {
		t.Fatalf("ReadTextFrame (bitmap): %v", err)
	}
	origin := BorderTop*FrameW + BorderLeft
	want := []byte{1, 0xA, 0xA, 0xA, 0xA, 0xA, 0xA, 1}
	for col, exp := range want {
		if got := f.Pixels[origin+col]; got != exp {
			t.Errorf("bitmap px[%d] = %d, want %d", col, got, exp)
		}
	}
}
