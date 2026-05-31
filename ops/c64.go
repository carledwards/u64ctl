package ops

import (
	"fmt"
	"strings"
	"time"

	"github.com/carledwards/u64ctl/u64"
)

// C64 memory locations used by the keyboard/STOP/screen operations.
const (
	kbBuffer     = 0x0277 // keyboard buffer (KEYD), 10 bytes
	kbBufferSize = 10
	kbCount      = 0x00C6 // number of chars waiting in the buffer (NDX)
	stopFlag     = 0x0091 // STOP/RVS key shadow flag
	screenRAM    = 0x0400 // default text-screen RAM base
	colorRAM     = 0xD800 // color RAM base (low nibble per cell)
	screenCols   = 40
	screenRows   = 25
)

// TypeText injects text into the C64 keyboard buffer as if it were typed at
// the keyboard. It writes up to kbBufferSize PETSCII codes to $0277 and then
// the count to $00C6 (written last, so the KERNAL never reads a half-filled
// buffer). For longer text it sends successive chunks, waiting for the
// KERNAL to drain the buffer (NDX back to 0) between chunks. Newlines become
// RETURN ($0D). Returns the number of characters injected.
//
// The machine must be running normally (KERNAL scanning the keyboard) for
// input to be consumed; if a chunk is not drained the call errors out.
func TypeText(c *u64.Client, text string) (int, error) {
	pet, err := asciiToPETSCII(text)
	if err != nil {
		return 0, err
	}
	sent := 0
	for off := 0; off < len(pet); off += kbBufferSize {
		end := min(off+kbBufferSize, len(pet))
		chunk := pet[off:end]
		if _, err := c.WriteMem(kbBuffer, chunk); err != nil {
			return sent, err
		}
		if _, err := c.WriteMem(kbCount, []byte{byte(len(chunk))}); err != nil {
			return sent, err
		}
		sent += len(chunk)
		if end < len(pet) { // more to send: let the KERNAL consume this chunk
			if err := waitKbDrain(c); err != nil {
				return sent, err
			}
		}
	}
	return sent, nil
}

// waitKbDrain polls the keyboard-buffer count until the KERNAL empties it.
func waitKbDrain(c *u64.Client) error {
	for range 100 {
		b, err := c.ReadMem(kbCount, 1)
		if err != nil {
			return err
		}
		if len(b) > 0 && b[0] == 0 {
			return nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return fmt.Errorf("keyboard buffer not draining; is the machine running and at a READY prompt?")
}

// asciiToPETSCII converts an ASCII/UTF-8 string into C64 PETSCII key codes
// for the keyboard buffer. Letters (either case) map to the unshifted
// PETSCII range $41-$5A; space, digits and the punctuation in $20-$3F pass
// through unchanged (PETSCII matches ASCII there); '@' maps to $40; '\n' and
// '\r' become RETURN ($0D). Any other rune is rejected.
func asciiToPETSCII(s string) ([]byte, error) {
	out := make([]byte, 0, len(s))
	for _, r := range s {
		switch {
		case r == '\n' || r == '\r':
			out = append(out, 0x0D)
		case r >= 'a' && r <= 'z':
			out = append(out, byte(r-'a')+0x41)
		case r >= 'A' && r <= 'Z':
			out = append(out, byte(r-'A')+0x41)
		case r == '@':
			out = append(out, 0x40)
		case r >= 0x20 && r <= 0x3F: // space, digits, punctuation
			out = append(out, byte(r))
		default:
			return nil, fmt.Errorf("cannot type character %q (no PETSCII keyboard code)", string(r))
		}
	}
	return out, nil
}

// Stop sends the BASIC STOP/BREAK signal by writing the STOP-key flag at
// $0091 several times. The KERNAL also writes this flag during keyboard
// scanning, so repeating the write avoids losing the race. It interrupts a
// running BASIC program (equivalent to pressing RUN/STOP).
func Stop(c *u64.Client) error {
	for range 5 {
		if _, err := c.WriteMem(stopFlag, []byte{0x7F}); err != nil {
			return err
		}
	}
	return nil
}

// Screen is a decoded text screen: Rows lines of Cols characters each,
// decoded from C64 screen-code memory into printable ASCII.
type Screen struct {
	Base  uint16   // screen RAM base the data was read from
	Cols  int      // characters per row
	Lines []string // one decoded string per screen row
}

// ReadScreen reads the default 40x25 text screen RAM ($0400) and decodes the
// C64 screen codes into text rows. It assumes the standard screen base;
// VIC-bank / $D018 autodetection is a later enhancement.
func ReadScreen(c *u64.Client) (Screen, error) {
	data, err := c.ReadMem(screenRAM, screenCols*screenRows)
	if err != nil {
		return Screen{}, err
	}
	// In Extended Background Color Mode ($D011 bit 6) the top 2 bits of each
	// screen code select a background color, not part of the glyph, so mask
	// them off before decoding to text — otherwise those cells read as codes
	// >63 and decode to '.'/'?'.
	var ecmMask byte = 0xFF
	if d011, err := c.ReadMem(0xD011, 1); err == nil && len(d011) == 1 && d011[0]&0x40 != 0 {
		ecmMask = 0x3F
	}
	scr := Screen{Base: screenRAM, Cols: screenCols, Lines: make([]string, 0, screenRows)}
	for row := range screenRows {
		var b strings.Builder
		for col := range screenCols {
			b.WriteByte(screenCodeToASCII(data[row*screenCols+col] & ecmMask))
		}
		scr.Lines = append(scr.Lines, b.String())
	}
	return scr, nil
}

// Video is a snapshot of the text-mode display: raw screen codes plus the
// per-cell color RAM and the border/background colors. Unlike ReadScreen
// (which decodes to ASCII text), it keeps the raw bytes so a richer frontend
// can map screen codes to glyphs and apply the C64 color palette itself.
type Video struct {
	Base        uint16  // screen RAM base the codes were read from
	Cols, Rows  int     // grid dimensions
	Codes       []byte  // Cols*Rows raw screen codes (reverse-video bit intact)
	Colors      []byte  // Cols*Rows color values, low nibble (0-15)
	Border      byte    // border color (0-15)
	Background  byte    // background color 0 ($D021); == Backgrounds[0]
	ECM         bool    // Extended Background Color Mode ($D011 bit 6)
	Backgrounds [4]byte // $D021-$D024; in ECM the code's top 2 bits pick which
}

// ReadVideo reads the text screen, its color RAM, and the border/background
// VIC registers ($D020/$D021). It assumes the standard screen ($0400) and
// color RAM ($D800) locations; VIC-bank autodetection is a later enhancement.
func ReadVideo(c *u64.Client) (Video, error) {
	n := screenCols * screenRows
	codes, err := c.ReadMem(screenRAM, n)
	if err != nil {
		return Video{}, err
	}
	colors, err := c.ReadMem(colorRAM, n)
	if err != nil {
		return Video{}, err
	}
	regs, err := c.ReadMem(0xD000, 0x2F) // all VIC regs: $D011 (ECM), $D020 border, $D021-$D024 backgrounds
	if err != nil {
		return Video{}, err
	}
	if len(codes) < n || len(colors) < n || len(regs) < 0x2F {
		return Video{}, fmt.Errorf("short video read (codes %d, colors %d, regs %d)", len(codes), len(colors), len(regs))
	}
	codes, colors = codes[:n], colors[:n]
	for i := range colors {
		colors[i] &= 0x0F
	}
	bgs := [4]byte{regs[0x21] & 0x0F, regs[0x22] & 0x0F, regs[0x23] & 0x0F, regs[0x24] & 0x0F}
	return Video{
		Base: screenRAM, Cols: screenCols, Rows: screenRows,
		Codes: codes, Colors: colors,
		Border: regs[0x20] & 0x0F, Background: bgs[0],
		ECM: regs[0x11]&0x40 != 0, Backgrounds: bgs,
	}, nil
}

// screenCodeToASCII maps a C64 screen (POKE) code to a printable ASCII byte.
// The reverse-video bit (7) is ignored, so reversed text and the common
// reversed-space fill ($A0) decode to their plain glyphs. Letters and the
// $20-$3F punctuation/digit range are recovered; graphics, the lowercase
// charset glyphs, and £/arrows fall back to '.'.
func screenCodeToASCII(code byte) byte {
	code &= 0x7F // ignore reverse-video bit
	switch {
	case code == 0:
		return '@'
	case code >= 1 && code <= 26:
		return 'A' + (code - 1)
	case code == 27:
		return '['
	case code == 29:
		return ']'
	case code >= 32 && code <= 63: // space, digits, punctuation == ASCII
		return code
	default:
		return '.'
	}
}
