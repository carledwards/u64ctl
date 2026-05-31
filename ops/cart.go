package ops

import (
	"encoding/binary"
	"fmt"
)

// crtSignature is the 16-byte magic at the start of every .crt cartridge image
// (the CCS64/VICE format). "C64 CARTRIDGE" padded to 16 bytes with spaces.
const crtSignature = "C64 CARTRIDGE   "

// IsCRT reports whether data already is a .crt cartridge image (so callers can
// run it as-is instead of wrapping a raw ROM).
func IsCRT(data []byte) bool {
	return len(data) >= len(crtSignature) && string(data[:len(crtSignature)]) == crtSignature
}

// CartInfo describes the cartridge mapping chosen for a raw ROM, for reporting.
type CartInfo struct {
	Mode  string // "ultimax8k" | "std8k" | "std16k"
	Load  uint16 // ROM load address ($E000 or $8000)
	EXROM byte   // EXROM line in the .crt header (0 = active/low)
	GAME  byte   // GAME line in the .crt header
	Size  int    // ROM image size in bytes
}

// crtChip is one CHIP packet payload: a ROM image at a load address.
type crtChip struct {
	bank uint16
	load uint16
	data []byte
}

// WrapROMAsCRT wraps a raw ROM image in a minimal .crt so it can be mounted via
// run_crt — the faithful way to run a cartridge (the device drives the real
// GAME/EXROM banking and boots the cart's own reset vector).
//
// mode selects the mapping; "" or "auto" detects it from the ROM size and, for
// 8K images, the reset vector at $1FFC (pointing into $E000-$FFFF => Ultimax at
// $E000, else standard 8K at $8000):
//
//	ultimax8k  EXROM=1 GAME=0  one 8K CHIP at $E000   (e.g. the MAX carts)
//	std8k      EXROM=0 GAME=1  one 8K CHIP at $8000   (CBM80 autostart)
//	std16k     EXROM=0 GAME=0  one 16K CHIP at $8000  ($8000-$BFFF)
func WrapROMAsCRT(rom []byte, mode string) ([]byte, CartInfo, error) {
	if mode == "" {
		mode = "auto"
	}
	if mode == "auto" {
		switch len(rom) {
		case 8192:
			reset := binary.LittleEndian.Uint16(rom[0x1FFC:]) // $FFFC reset vector
			if reset >= 0xE000 {
				mode = "ultimax8k"
			} else {
				mode = "std8k"
			}
		case 16384:
			mode = "std16k"
		default:
			return nil, CartInfo{}, fmt.Errorf("can't auto-detect cartridge mapping for a %d-byte ROM; pass -cart-mode (ultimax8k|std8k|std16k)", len(rom))
		}
	}

	var info CartInfo
	switch mode {
	case "ultimax8k":
		if len(rom) != 8192 {
			return nil, CartInfo{}, fmt.Errorf("ultimax8k expects an 8192-byte ROM, got %d", len(rom))
		}
		info = CartInfo{Mode: mode, Load: 0xE000, EXROM: 1, GAME: 0, Size: len(rom)}
	case "std8k":
		if len(rom) != 8192 {
			return nil, CartInfo{}, fmt.Errorf("std8k expects an 8192-byte ROM, got %d", len(rom))
		}
		info = CartInfo{Mode: mode, Load: 0x8000, EXROM: 0, GAME: 1, Size: len(rom)}
	case "std16k":
		if len(rom) != 16384 {
			return nil, CartInfo{}, fmt.Errorf("std16k expects a 16384-byte ROM, got %d", len(rom))
		}
		info = CartInfo{Mode: mode, Load: 0x8000, EXROM: 0, GAME: 0, Size: len(rom)}
	default:
		return nil, CartInfo{}, fmt.Errorf("unknown cartridge mode %q (want auto|ultimax8k|std8k|std16k)", mode)
	}

	crt := buildCRT("", info.EXROM, info.GAME, 0, []crtChip{{bank: 0, load: info.Load, data: rom}})
	return crt, info, nil
}

// buildCRT assembles a .crt image: the 64-byte header followed by one CHIP
// packet per ROM image. hwType 0 is the generic cartridge (Ultimax vs. normal
// is decided by the exrom/game line bytes).
func buildCRT(name string, exrom, game byte, hwType uint16, chips []crtChip) []byte {
	hdr := make([]byte, 0x40)
	copy(hdr[0:], crtSignature)
	binary.BigEndian.PutUint32(hdr[0x10:], 0x40) // header length
	binary.BigEndian.PutUint16(hdr[0x14:], 0x100) // version 1.0
	binary.BigEndian.PutUint16(hdr[0x16:], hwType)
	hdr[0x18] = exrom
	hdr[0x19] = game
	// hdr[0x1A:0x20] reserved (zero)
	copy(hdr[0x20:0x40], name) // 32-byte name, space for it left zero-padded

	out := hdr
	for _, ch := range chips {
		pkt := make([]byte, 0x10)
		copy(pkt[0:], "CHIP")
		binary.BigEndian.PutUint32(pkt[0x04:], uint32(0x10+len(ch.data))) // total packet length
		binary.BigEndian.PutUint16(pkt[0x08:], 0)                         // chip type 0 = ROM
		binary.BigEndian.PutUint16(pkt[0x0A:], ch.bank)
		binary.BigEndian.PutUint16(pkt[0x0C:], ch.load)
		binary.BigEndian.PutUint16(pkt[0x0E:], uint16(len(ch.data)))
		out = append(out, pkt...)
		out = append(out, ch.data...)
	}
	return out
}
