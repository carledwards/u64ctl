package ops

import (
	"encoding/binary"
	"testing"
)

// rom8k builds an 8K image whose $FFFC reset vector is `reset`.
func rom8k(reset uint16) []byte {
	rom := make([]byte, 8192)
	binary.LittleEndian.PutUint16(rom[0x1FFC:], reset)
	return rom
}

func TestWrapROMAutodetect(t *testing.T) {
	cases := []struct {
		name      string
		rom       []byte
		wantMode  string
		wantLoad  uint16
		wantEXROM byte
		wantGAME  byte
	}{
		{"ultimax 8k via reset vector", rom8k(0xE000), "ultimax8k", 0xE000, 1, 0},
		{"standard 8k via reset vector", rom8k(0x8009), "std8k", 0x8000, 0, 1},
		{"standard 16k", make([]byte, 16384), "std16k", 0x8000, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			crt, info, err := WrapROMAsCRT(tc.rom, "auto")
			if err != nil {
				t.Fatalf("WrapROMAsCRT: %v", err)
			}
			if info.Mode != tc.wantMode || info.Load != tc.wantLoad || info.EXROM != tc.wantEXROM || info.GAME != tc.wantGAME {
				t.Fatalf("info = %+v, want mode=%s load=$%04X exrom=%d game=%d",
					info, tc.wantMode, tc.wantLoad, tc.wantEXROM, tc.wantGAME)
			}
			if !IsCRT(crt) {
				t.Fatal("output is not recognized as a .crt")
			}
			// Header: load/exrom/game and one CHIP packet of the right size + addr.
			if crt[0x18] != tc.wantEXROM || crt[0x19] != tc.wantGAME {
				t.Errorf("header EXROM/GAME = %d/%d, want %d/%d", crt[0x18], crt[0x19], tc.wantEXROM, tc.wantGAME)
			}
			if string(crt[0x40:0x44]) != "CHIP" {
				t.Fatalf("missing CHIP packet at $40: %q", crt[0x40:0x44])
			}
			if got := binary.BigEndian.Uint16(crt[0x4C:]); got != tc.wantLoad {
				t.Errorf("CHIP load addr = $%04X, want $%04X", got, tc.wantLoad)
			}
			if got := int(binary.BigEndian.Uint16(crt[0x4E:])); got != len(tc.rom) {
				t.Errorf("CHIP size = %d, want %d", got, len(tc.rom))
			}
			if len(crt) != 0x40+0x10+len(tc.rom) {
				t.Errorf("crt len = %d, want %d", len(crt), 0x40+0x10+len(tc.rom))
			}
		})
	}
}

func TestWrapROMSizeMismatch(t *testing.T) {
	if _, _, err := WrapROMAsCRT(make([]byte, 8192), "std16k"); err == nil {
		t.Error("expected error wrapping an 8K ROM as std16k")
	}
	if _, _, err := WrapROMAsCRT(make([]byte, 4096), "auto"); err == nil {
		t.Error("expected error auto-detecting a 4K ROM")
	}
}

func TestIsCRT(t *testing.T) {
	if !IsCRT([]byte(crtSignature + "rest")) {
		t.Error("signature should be detected as .crt")
	}
	if IsCRT([]byte("not a cartridge")) {
		t.Error("arbitrary bytes should not be a .crt")
	}
}
