package ops

import _ "embed"

// charROM is the C64 character generator ROM (4 KB): two 2 KB sets —
// uppercase/graphics at 0..2047, lowercase/uppercase at 2048..4095. Each
// glyph is 8 bytes (8x8 1bpp). It's embedded rather than read from the device
// because the chargen sits behind the I/O area and the REST readmem can't
// bank it in (a DMA write to the $0001 processor port doesn't change the
// 6510's banking). The ROM is fixed across all C64s, so embedding is exact.
//
//go:embed chargen.bin
var charROM []byte

// CharROM returns the embedded character ROM (4096 bytes).
func CharROM() []byte { return charROM }
