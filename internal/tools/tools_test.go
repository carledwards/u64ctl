package tools

import "testing"

func TestArgAddr(t *testing.T) {
	cases := []struct {
		in   any
		want uint16
		ok   bool
	}{
		{"$C000", 0xC000, true},
		{"0xC000", 0xC000, true},
		{"C000", 0, false}, // bare hex now rejected (needs $/0x)
		{"49152", 49152, true},
		{float64(256), 256, true},
		{"", 0, false},
		{"xyz", 0, false},
	}
	for _, c := range cases {
		got, err := argAddr(map[string]any{"address": c.in}, "address")
		if c.ok && err != nil {
			t.Errorf("argAddr(%v): unexpected error %v", c.in, err)
			continue
		}
		if !c.ok {
			if err == nil {
				t.Errorf("argAddr(%v): expected error, got %04X", c.in, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("argAddr(%v) = %04X, want %04X", c.in, got, c.want)
		}
	}
}

func TestArgAddrMissing(t *testing.T) {
	if _, err := argAddr(map[string]any{}, "address"); err == nil {
		t.Fatal("expected error for missing key")
	}
}

func TestArgInt(t *testing.T) {
	if got := argInt(map[string]any{"length": float64(32)}, "length", 256); got != 32 {
		t.Errorf("float64: got %d, want 32", got)
	}
	if got := argInt(map[string]any{"length": "48"}, "length", 256); got != 48 {
		t.Errorf("string: got %d, want 48", got)
	}
	if got := argInt(map[string]any{}, "length", 256); got != 256 {
		t.Errorf("default: got %d, want 256", got)
	}
}
