// Package render turns the structured results produced by the ops package
// into human-readable text for the terminal frontends (CLI and MCP). It is
// the one place display formatting lives, so both frontends emit byte-
// identical output and a structured consumer (WASM/JS, a future web UI) can
// skip it entirely and format the typed data itself.
package render

import (
	"fmt"
	"strings"

	"github.com/carledwards/go6asm/disasm"
	"github.com/carledwards/u64ctl/ops"
)

// Info renders device info and API version.
func Info(r ops.InfoResult) string {
	return fmt.Sprintf("info: %s\nversion: %s", r.Info, r.Version)
}

// Disasm renders decoded instruction lines as a 6502 listing.
func Disasm(lines []disasm.Line) string {
	return disasm.Render(lines)
}

// Write renders a memory-write confirmation for n bytes starting at addr.
func Write(addr uint16, n int) string {
	if n <= 0 {
		return fmt.Sprintf("wrote 0 bytes to $%04X", addr)
	}
	return fmt.Sprintf("wrote %d byte(s) to $%04X-$%04X", n, addr, addr+uint16(n-1))
}

// Run renders a load/run confirmation.
func Run(r ops.RunResult) string {
	verb := "running"
	if r.Loaded {
		verb = "loaded"
	}
	return fmt.Sprintf("%s %d-byte program at $%04X: %s", verb, r.CodeLen, r.LoadAddr, r.Response)
}

// Machine renders a machine-command confirmation.
func Machine(cmd, resp string) string {
	return fmt.Sprintf("machine:%s -> %s", cmd, resp)
}

// Screen renders a decoded text screen as its rows, one per line.
func Screen(s ops.Screen) string {
	var b strings.Builder
	for _, line := range s.Lines {
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// HexDump renders data as a classic address/hex/ASCII dump.
func HexDump(origin uint16, data []byte) string {
	var b strings.Builder
	for i := 0; i < len(data); i += 16 {
		end := min(i+16, len(data))
		row := data[i:end]
		fmt.Fprintf(&b, "%04X  ", origin+uint16(i))
		for j := range 16 {
			if j < len(row) {
				fmt.Fprintf(&b, "%02X ", row[j])
			} else {
				b.WriteString("   ")
			}
			if j == 7 {
				b.WriteByte(' ')
			}
		}
		b.WriteString(" |")
		for _, ch := range row {
			if ch >= 0x20 && ch < 0x7f {
				b.WriteByte(ch)
			} else {
				b.WriteByte('.')
			}
		}
		b.WriteString("|\n")
	}
	if b.Len() == 0 {
		return "(no data)"
	}
	return b.String()
}
