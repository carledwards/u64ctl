package ops

import "testing"

func TestAsciiToPETSCII(t *testing.T) {
	cases := []struct {
		in   string
		want []byte
	}{
		{"RUN", []byte{0x52, 0x55, 0x4E}},
		{"run", []byte{0x52, 0x55, 0x4E}},         // lowercase folds to same range
		{"RUN\n", []byte{0x52, 0x55, 0x4E, 0x0D}}, // newline -> RETURN
		{"10 ?1", []byte{0x31, 0x30, 0x20, 0x3F, 0x31}},
		{"@", []byte{0x40}},
	}
	for _, c := range cases {
		got, err := asciiToPETSCII(c.in)
		if err != nil {
			t.Errorf("asciiToPETSCII(%q): %v", c.in, err)
			continue
		}
		if string(got) != string(c.want) {
			t.Errorf("asciiToPETSCII(%q) = % X, want % X", c.in, got, c.want)
		}
	}
	if _, err := asciiToPETSCII("café"); err == nil {
		t.Error("expected error for non-PETSCII rune")
	}
}

func TestScreenCodeToASCII(t *testing.T) {
	cases := []struct {
		code byte
		want byte
	}{
		{0x00, '@'},
		{0x01, 'A'},
		{0x1A, 'Z'},
		{0x20, ' '}, // space
		{0x30, '0'},
		{0x3F, '?'},
		{0xA0, ' '}, // reversed space (bit7 ignored) -> space
		{0x81, 'A'}, // reversed 'A'
		{0x40, '.'}, // graphics -> placeholder
	}
	for _, c := range cases {
		if got := screenCodeToASCII(c.code); got != c.want {
			t.Errorf("screenCodeToASCII(%#02x) = %q, want %q", c.code, got, c.want)
		}
	}
}
