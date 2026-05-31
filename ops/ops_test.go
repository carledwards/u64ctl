package ops

import "testing"

func TestParseAddr(t *testing.T) {
	cases := []struct {
		in   string
		want uint16
		ok   bool
	}{
		{"$C000", 0xC000, true},
		{"0xC000", 0xC000, true},
		{"0XC000", 0xC000, true},
		{"0x0340", 0x0340, true}, // prefixed hex
		{"C000", 0, false},       // bare hex now rejected (needs $/0x)
		{"49152", 49152, true},   // decimal
		{"1000", 1000, true},     // bare digits are decimal
		{"0340", 340, true},      // bare digits are decimal (not hex $0340)
		{"$ffff", 0xFFFF, true},  // lower-case hex
		{"$10000", 0x0000, true}, // wraps to 16-bit
		{"", 0, false},
		{"xyz", 0, false},
	}
	for _, c := range cases {
		got, err := ParseAddr(c.in)
		if c.ok && err != nil {
			t.Errorf("ParseAddr(%q): unexpected error %v", c.in, err)
			continue
		}
		if !c.ok {
			if err == nil {
				t.Errorf("ParseAddr(%q): expected error, got %04X", c.in, got)
			}
			continue
		}
		if got != c.want {
			t.Errorf("ParseAddr(%q) = %04X, want %04X", c.in, got, c.want)
		}
	}
}

func TestParseHexBytes(t *testing.T) {
	want := []byte{0xA9, 0x00, 0x8D, 0x20, 0xD0}
	ins := []string{
		"A9 00 8D 20 D0",
		"a9008d20d0",
		"A9,00,8D,20,D0",
		"$A9 $00 $8D $20 $D0",
		"0xA9 0x00 0x8D 0x20 0xD0",
		"  A9\t00\n8D 20 D0 ",
	}
	for _, in := range ins {
		got, err := ParseHexBytes(in)
		if err != nil {
			t.Errorf("ParseHexBytes(%q): %v", in, err)
			continue
		}
		if string(got) != string(want) {
			t.Errorf("ParseHexBytes(%q) = % X, want % X", in, got, want)
		}
	}
}

func TestParseHexBytesErrors(t *testing.T) {
	for _, in := range []string{"", "a9008d2", "ZZ", "A9 GG", "A9 000"} {
		if got, err := ParseHexBytes(in); err == nil {
			t.Errorf("ParseHexBytes(%q): expected error, got % X", in, got)
		}
	}
}
