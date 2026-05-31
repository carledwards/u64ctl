package ops

import (
	"fmt"

	"github.com/carledwards/u64ctl/u64"
)

// Sprite is one decoded VIC-II hardware sprite. X/Y are in 320x200 display
// pixel space (the VIC's raw $D000/$D001-style coordinates minus the
// top-left display offset of 24,50), so they can be negative when a sprite
// straddles the border. Data is the raw 63-byte shape (21 rows x 3 bytes).
type Sprite struct {
	Index      int
	Enabled    bool
	X, Y       int
	Color      byte // 0-15
	MultiColor bool
	ExpandX    bool
	ExpandY    bool
	Data       []byte // 63 bytes
}

// Sprites is a snapshot of all eight VIC-II sprites plus the shared colors
// needed to render them.
type Sprites struct {
	Background byte // $D021, 0-15 (canvas fill)
	MC0, MC1   byte // shared sprite multicolor regs $D025/$D026, 0-15
	Sprites    [8]Sprite
}

// spriteDisplayX/Y are the VIC sprite-coordinate offsets that map to the
// top-left pixel of the 320x200 display.
const (
	spriteDisplayX = 24
	spriteDisplayY = 50
)

// ReadSprites reads the VIC-II sprite registers, the active VIC bank, the
// sprite data pointers, and each sprite's 63-byte shape, returning a decoded
// snapshot. It assumes standard register/bank layout; like ReadVideo it does
// no autodetection beyond the VIC bank + video-matrix base in $D018.
func ReadSprites(c *u64.Client) (Sprites, error) {
	// $D000-$D02E: positions, MSB, enable, control regs, $D018, expand,
	// multicolor, background, and the sprite/shared colors — all in one read.
	regs, err := c.ReadMem(0xD000, 0x2F)
	if err != nil {
		return Sprites{}, err
	}
	if len(regs) < 0x2F {
		return Sprites{}, fmt.Errorf("short VIC register read (%d bytes)", len(regs))
	}
	bankByte, err := c.ReadMem(0xDD00, 1) // CIA2: low 2 bits select the VIC bank (inverted)
	if err != nil {
		return Sprites{}, err
	}
	bankBase := uint16(3-int(bankByte[0]&0x03)) * 0x4000
	screenBase := bankBase + uint16((regs[0x18]>>4)&0x0F)*0x0400
	ptrs, err := c.ReadMem(screenBase+0x03F8, 8) // sprite data pointers
	if err != nil {
		return Sprites{}, err
	}
	if len(ptrs) < 8 {
		return Sprites{}, fmt.Errorf("short sprite-pointer read (%d bytes)", len(ptrs))
	}

	out := Sprites{
		Background: regs[0x21] & 0x0F,
		MC0:        regs[0x25] & 0x0F,
		MC1:        regs[0x26] & 0x0F,
	}
	for n := range 8 {
		bit := byte(1) << n
		enabled := regs[0x15]&bit != 0
		// Only read shape data for enabled sprites — the device is sensitive
		// to request volume, and this is the bulk of a poll cycle. Disabled
		// sprites get nil data (they aren't drawn anyway).
		var data []byte
		if enabled {
			if data, err = c.ReadMem(bankBase+uint16(ptrs[n])*64, 63); err != nil {
				return Sprites{}, err
			}
		}
		rawX := int(regs[2*n])
		if regs[0x10]&bit != 0 {
			rawX += 256
		}
		out.Sprites[n] = Sprite{
			Index:      n,
			Enabled:    enabled,
			X:          rawX - spriteDisplayX,
			Y:          int(regs[2*n+1]) - spriteDisplayY,
			Color:      regs[0x27+n] & 0x0F,
			MultiColor: regs[0x1C]&bit != 0,
			ExpandX:    regs[0x1D]&bit != 0,
			ExpandY:    regs[0x17]&bit != 0,
			Data:       data,
		}
	}
	return out, nil
}
