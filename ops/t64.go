package ops

import (
	"encoding/binary"
	"fmt"
	"strings"
)

// T64Entry is one program stored inside a .t64 tape image. The raw data does
// NOT carry a 2-byte load-address header (the load address lives in the
// directory entry); PRG re-attaches it.
type T64Entry struct {
	Name  string // directory name (PETSCII), trimmed
	Start uint16 // load address
	End   uint16 // declared end address (often unreliable in the wild)
	data  []byte // program bytes, no load-address header
}

// Size is the number of program bytes (excluding the load-address header).
func (e T64Entry) Size() int { return len(e.data) }

// PRG returns the entry as a .prg image: 2-byte little-endian load address
// followed by the program bytes — the form RunPRG/run_prg expects.
func (e T64Entry) PRG() []byte {
	out := make([]byte, 2+len(e.data))
	binary.LittleEndian.PutUint16(out, e.Start)
	copy(out[2:], e.data)
	return out
}

// IsT64 reports whether data looks like a T64 tape image (a "...tape..." magic
// in the 32-byte descriptor).
func IsT64(data []byte) bool {
	if len(data) < 64 {
		return false
	}
	sig := strings.ToLower(string(data[:32]))
	return strings.Contains(sig, "c64") && strings.Contains(sig, "tape")
}

// ParseT64 parses a .t64 tape image into its used program entries (in directory
// order). It tolerates the format's notoriously unreliable end addresses by
// clamping each program to the bytes actually available before the next entry's
// data (or end of file).
func ParseT64(data []byte) ([]T64Entry, error) {
	if !IsT64(data) {
		return nil, fmt.Errorf("not a T64 tape image (bad signature)")
	}
	maxEntries := int(binary.LittleEndian.Uint16(data[0x22:]))
	if maxEntries == 0 {
		return nil, fmt.Errorf("T64 declares no directory entries")
	}

	// First pass: collect raw (type, start, end, offset, name) for every used
	// slot, so we can bound each program's data by the next entry's offset.
	type raw struct {
		start, end   uint16
		offset       int
		name         string
	}
	var raws []raw
	for i := range maxEntries {
		off := 0x40 + i*32
		if off+32 > len(data) {
			break
		}
		e := data[off : off+32]
		if e[0] == 0 { // free slot
			continue
		}
		raws = append(raws, raw{
			start:  binary.LittleEndian.Uint16(e[2:]),
			end:    binary.LittleEndian.Uint16(e[4:]),
			offset: int(binary.LittleEndian.Uint32(e[8:])),
			name:   trimPETSCII(e[16:32]),
		})
	}
	if len(raws) == 0 {
		return nil, fmt.Errorf("T64 has no used entries")
	}

	out := make([]T64Entry, 0, len(raws))
	for _, r := range raws {
		if r.offset < 0 || r.offset > len(data) {
			return nil, fmt.Errorf("entry %q: data offset $%X out of range", r.name, r.offset)
		}
		// Upper bound = the nearest other entry's data offset above this one,
		// else end of file. Guards multi-program images and bad end addresses.
		limit := len(data)
		for _, o := range raws {
			if o.offset > r.offset && o.offset < limit {
				limit = o.offset
			}
		}
		avail := limit - r.offset
		declared := int(r.end) - int(r.start)
		size := declared
		if size <= 0 || size > avail {
			size = avail
		}
		out = append(out, T64Entry{
			Name:  r.name,
			Start: r.start,
			End:   r.end,
			data:  data[r.offset : r.offset+size],
		})
	}
	return out, nil
}

// trimPETSCII converts a fixed-width PETSCII directory name to a trimmed string.
// The printable PETSCII letters/digits/punctuation overlap ASCII; padding is
// $20 or $A0 (shifted space). Non-printable bytes become '.'.
func trimPETSCII(b []byte) string {
	var sb strings.Builder
	for _, c := range b {
		switch {
		case c == 0xA0: // shifted-space padding
			sb.WriteByte(' ')
		case c >= 0x20 && c < 0x80:
			sb.WriteByte(c)
		default:
			sb.WriteByte('.')
		}
	}
	return strings.TrimRight(sb.String(), " .")
}
