package render

import "testing"

func TestHexDump(t *testing.T) {
	data := []byte{0xA9, 0x00, 0x8D, 0x20, 0xD0, 0x41, 0x42, 0x43}
	got := HexDump(0xC000, data)
	want := "C000  A9 00 8D 20 D0 41 42 43                           |... .ABC|\n"
	if got != want {
		t.Errorf("HexDump mismatch:\n got: %q\nwant: %q", got, want)
	}
	if HexDump(0, nil) != "(no data)" {
		t.Error("empty dump should be (no data)")
	}
}
