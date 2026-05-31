package ops

import (
	"encoding/binary"
	"testing"
)

// buildT64 assembles a minimal one-entry T64 around program bytes loaded at
// `start`, mirroring the real DIAMONDM.T64 layout (header + one 32-byte dir
// entry, data at $60).
func buildT64(name string, start, end uint16, data []byte) []byte {
	buf := make([]byte, 0x60+len(data))
	copy(buf[0:], "C64 tape image file")
	binary.LittleEndian.PutUint16(buf[0x20:], 0x0100) // version
	binary.LittleEndian.PutUint16(buf[0x22:], 1)      // max entries
	binary.LittleEndian.PutUint16(buf[0x24:], 1)      // used entries
	copy(buf[0x28:], "TEST TAPE")
	// directory entry at $40
	buf[0x40] = 0x01 // used (normal tape file)
	buf[0x41] = 0x82 // PRG
	binary.LittleEndian.PutUint16(buf[0x42:], start)
	binary.LittleEndian.PutUint16(buf[0x44:], end)
	binary.LittleEndian.PutUint32(buf[0x48:], 0x60) // data offset
	copy(buf[0x50:], name)
	copy(buf[0x60:], data)
	return buf
}

func TestParseT64(t *testing.T) {
	prog := []byte{0x0b, 0x08, 0xef, 0x00, 0x9e, '2', '0', '6', '1', 0x00}
	t64 := buildT64("DIAMOND MINE+", 0x0801, 0x0801+uint16(len(prog)), prog)

	if !IsT64(t64) {
		t.Fatal("IsT64 = false for a valid image")
	}
	entries, err := ParseT64(t64)
	if err != nil {
		t.Fatalf("ParseT64: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("got %d entries, want 1", len(entries))
	}
	e := entries[0]
	if e.Name != "DIAMOND MINE+" {
		t.Errorf("name = %q, want %q", e.Name, "DIAMOND MINE+")
	}
	if e.Start != 0x0801 {
		t.Errorf("start = $%04X, want $0801", e.Start)
	}
	if e.Size() != len(prog) {
		t.Errorf("size = %d, want %d", e.Size(), len(prog))
	}
	// PRG = 2-byte LE load address + data.
	prg := e.PRG()
	if prg[0] != 0x01 || prg[1] != 0x08 {
		t.Errorf("PRG load header = %02x %02x, want 01 08", prg[0], prg[1])
	}
	if string(prg[2:]) != string(prog) {
		t.Error("PRG body does not match program bytes")
	}
}

func TestParseT64BadEndAddress(t *testing.T) {
	prog := []byte{1, 2, 3, 4, 5}
	// Bogus end ($C3C6, a classic broken T64 value) must clamp to available data.
	t64 := buildT64("BROKEN", 0x0801, 0xC3C6, prog)
	entries, err := ParseT64(t64)
	if err != nil {
		t.Fatalf("ParseT64: %v", err)
	}
	if entries[0].Size() != len(prog) {
		t.Errorf("size = %d, want %d (clamped to file)", entries[0].Size(), len(prog))
	}
}

func TestIsT64Rejects(t *testing.T) {
	if IsT64([]byte("not a tape at all, just text padding padding pad")) {
		t.Error("non-T64 accepted")
	}
}
