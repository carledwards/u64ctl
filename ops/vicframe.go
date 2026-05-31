package ops

import (
	"fmt"

	"github.com/carledwards/u64ctl/u64"
)

// Frame is a rendered VIC display: a FrameW x FrameH buffer of color indices
// (0-15), row-major. The 320x200 display window sits inside a border region
// pre-filled with the border color, so border-parked sprites (composited by
// the frontend) and the border itself show. This is the "what the screen looks
// like" composite that the graphics view turns into pixels.
type Frame struct {
	Pixels []byte // FrameW*FrameH color indices
	Border byte   // 0-15 ($D020)
}

// Display geometry. The VIC's 320x200 display window is framed by a slice of
// the visible border (margins approximate the full PAL visible raster), so the
// Screen can show the border color and sprites parked in the border. Sprite
// display coordinates (ReadSprites returns raw VIC coords minus the 24,50
// display offset) map into the frame at (BorderLeft+X, BorderTop+Y).
const (
	DisplayW = 320
	DisplayH = 200

	BorderLeft   = 42
	BorderRight  = 42
	BorderTop    = 42
	BorderBottom = 42

	FrameW = BorderLeft + DisplayW + BorderRight // 404
	FrameH = BorderTop + DisplayH + BorderBottom  // 284
)

// newFrameBuffer returns a full FrameW*FrameH buffer pre-filled with the border
// color; renderers then paint the 320x200 display window into the interior.
func newFrameBuffer(border byte) []byte {
	px := make([]byte, FrameW*FrameH)
	for i := range px {
		px[i] = border
	}
	return px
}

// ReadTextFrame renders the current VIC display to a bordered Frame. It reads
// the VIC registers to locate the video matrix and char/bitmap base (honoring
// the VIC bank), then composites the screen. Despite the name it dispatches on
// the display mode: hi-res/multicolor BITMAP mode ($D011 bit 5) is rendered
// from the 8KB bitmap, otherwise each 40x25 cell's 8x8 glyph is composited.
//
// Text modes handled: hi-res, Extended Background Color, and multicolor
// character mode. Glyphs come from the embedded character ROM when the char
// base points at the ROM shadow, else are read live from device RAM (custom
// fonts). Sprites are overlaid by the frontend, not here.
func ReadTextFrame(c *u64.Client) (Frame, error) {
	regs, err := c.ReadMem(0xD000, 0x2F)
	if err != nil {
		return Frame{}, err
	}
	if len(regs) < 0x2F {
		return Frame{}, fmt.Errorf("short VIC read")
	}
	bankByte, err := c.ReadMem(0xDD00, 1)
	if err != nil {
		return Frame{}, err
	}
	bankBase := uint16(3-int(bankByte[0]&0x03)) * 0x4000
	d018 := regs[0x18]
	screenBase := bankBase + uint16((d018>>4)&0x0F)*0x0400
	charBase := bankBase + uint16((d018>>1)&0x07)*0x0800

	// Bitmap mode ($D011 bit 5): pixels come from an 8KB bitmap and the screen
	// matrix holds per-cell colors — a different path from the glyph composite.
	if regs[0x11]&0x20 != 0 {
		return readBitmapFrame(c, regs, bankBase, screenBase, d018)
	}

	// Extended Background Color Mode ($D011 bit 6): the glyph index is the
	// low 6 bits of the screen code; the top 2 bits select one of four
	// background colors ($D021-$D024). Otherwise it's plain hi-res text with
	// a single background ($D021).
	ecm := regs[0x11]&0x40 != 0
	bgColors := [4]byte{regs[0x21] & 0x0F, regs[0x22] & 0x0F, regs[0x23] & 0x0F, regs[0x24] & 0x0F}

	// Multicolor character mode ($D016 bit 4): cells whose color-RAM nibble has
	// bit 3 set are drawn at half horizontal resolution — each char-row byte is
	// 4 two-bit pixels (2 hi-res wide each) selecting background/$D022/$D023/
	// (color RAM & 7). Cells with bit 3 clear stay hi-res in the low 3 colors.
	mcm := regs[0x16]&0x10 != 0 && !ecm
	mc1, mc2 := bgColors[1], bgColors[2] // $D022, $D023

	codes, err := c.ReadMem(screenBase, 1000)
	if err != nil {
		return Frame{}, err
	}
	colors, err := c.ReadMem(colorRAM, 1000)
	if err != nil {
		return Frame{}, err
	}
	if len(codes) < 1000 || len(colors) < 1000 {
		return Frame{}, fmt.Errorf("short screen/color read")
	}

	// Glyph bytes: the char ROM (banks 0/2 at the $1000/$1800 shadow) or a
	// live RAM font otherwise.
	var chars []byte
	romUpper := (bankBase == 0x0000 || bankBase == 0x8000) && charBase == bankBase+0x1000
	romLower := (bankBase == 0x0000 || bankBase == 0x8000) && charBase == bankBase+0x1800
	switch {
	case romUpper && len(charROM) >= 2048:
		chars = charROM[0:2048]
	case romLower && len(charROM) >= 4096:
		chars = charROM[2048:4096]
	default:
		if chars, err = c.ReadMem(charBase, 2048); err != nil {
			return Frame{}, err
		}
	}
	if len(chars) < 2048 {
		return Frame{}, fmt.Errorf("short charset (%d bytes)", len(chars))
	}

	px := newFrameBuffer(regs[0x20] & 0x0F)
	for cy := range 25 {
		for cx := range 40 {
			code := codes[cy*40+cx]
			colorNib := colors[cy*40+cx] & 0x0F
			bg := bgColors[0]
			if ecm {
				bg = bgColors[code>>6]
				code &= 0x3F // only the low 6 bits index the glyph in ECM
			}
			glyph := int(code) * 8

			if mcm && colorNib&0x08 != 0 {
				// Multicolor cell: 4 two-bit pixels per row, each 2 hi-res wide.
				cellColor := colorNib & 0x07
				for row := range 8 {
					bits := chars[glyph+row]
					dst := (BorderTop+cy*8+row)*FrameW + BorderLeft + cx*8
					for pair := range 4 {
						var col byte
						switch (bits >> (6 - pair*2)) & 0x03 {
						case 0:
							col = bgColors[0]
						case 1:
							col = mc1
						case 2:
							col = mc2
						case 3:
							col = cellColor
						}
						px[dst+pair*2] = col
						px[dst+pair*2+1] = col
					}
				}
				continue
			}

			// Hi-res cell. In multicolor mode the foreground is only the low 3
			// color-RAM bits (bit 3 is the per-cell multicolor flag).
			fg := colorNib
			if mcm {
				fg = colorNib & 0x07
			}
			for row := range 8 {
				bits := chars[glyph+row]
				dst := (BorderTop+cy*8+row)*FrameW + BorderLeft + cx*8
				for col := range 8 {
					if bits&(0x80>>col) != 0 {
						px[dst+col] = fg
					} else {
						px[dst+col] = bg
					}
				}
			}
		}
	}
	return Frame{Pixels: px, Border: regs[0x20] & 0x0F}, nil
}

// readBitmapFrame renders VIC bitmap mode into the bordered Frame. The bitmap base
// is $0000 or $2000 within the VIC bank ($D018 bit 3); the screen matrix at
// screenBase carries per-cell colors.
//
//	hi-res ($D016 bit4=0): 1 bit/pixel; matrix nibbles = fg (set) / bg (clear)
//	multicolor (bit4=1):   2 bits/pixel, each 2 wide; 00=$D021, 01=matrix hi,
//	                       10=matrix lo, 11=color RAM
func readBitmapFrame(c *u64.Client, regs []byte, bankBase, screenBase uint16, d018 byte) (Frame, error) {
	bitmapBase := bankBase + uint16(d018&0x08)*0x400 // bit 3 -> $2000
	matrix, err := c.ReadMem(screenBase, 1000)
	if err != nil {
		return Frame{}, err
	}
	bitmap, err := c.ReadMem(bitmapBase, 8000)
	if err != nil {
		return Frame{}, err
	}
	if len(matrix) < 1000 || len(bitmap) < 8000 {
		return Frame{}, fmt.Errorf("short bitmap read (matrix %d, bitmap %d)", len(matrix), len(bitmap))
	}

	mcm := regs[0x16]&0x10 != 0
	bg0 := regs[0x21] & 0x0F
	var cram []byte
	if mcm {
		if cram, err = c.ReadMem(colorRAM, 1000); err != nil {
			return Frame{}, err
		}
		if len(cram) < 1000 {
			return Frame{}, fmt.Errorf("short color read (%d)", len(cram))
		}
	}

	px := newFrameBuffer(regs[0x20] & 0x0F)
	for cy := range 25 {
		for cx := range 40 {
			cell := cy*40 + cx
			mcol := matrix[cell]
			base := cell * 8
			if mcm {
				c01, c10, c11 := mcol>>4, mcol&0x0F, cram[cell]&0x0F
				for row := range 8 {
					bits := bitmap[base+row]
					dst := (BorderTop+cy*8+row)*FrameW + BorderLeft + cx*8
					for pair := range 4 {
						var col byte
						switch (bits >> (6 - pair*2)) & 0x03 {
						case 0:
							col = bg0
						case 1:
							col = c01
						case 2:
							col = c10
						case 3:
							col = c11
						}
						px[dst+pair*2] = col
						px[dst+pair*2+1] = col
					}
				}
				continue
			}
			fg, bg := mcol>>4, mcol&0x0F
			for row := range 8 {
				bits := bitmap[base+row]
				dst := (BorderTop+cy*8+row)*FrameW + BorderLeft + cx*8
				for x := range 8 {
					if bits&(0x80>>x) != 0 {
						px[dst+x] = fg
					} else {
						px[dst+x] = bg
					}
				}
			}
		}
	}
	return Frame{Pixels: px, Border: regs[0x20] & 0x0F}, nil
}
