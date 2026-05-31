// Package ops holds the frontend-agnostic Ultimate 64 operations shared by
// every face of the tool: the CLI, the MCP server, and the WASM library.
// Each verb takes a *u64.Client plus typed arguments, performs the device
// interaction, and returns *structured data* (bytes, decoded instructions,
// small result structs) — never pre-formatted display text. Turning those
// results into human-readable strings is the job of the separate render
// package, so a structured consumer (WASM/JS, a future web UI) can bind to
// the same core without parsing strings back apart.
//
// The input-parsing helpers (addresses, hex bytes) live here too, since
// accepting identical syntax everywhere is logic, not presentation.
//
// The rule that keeps the frontends from drifting: logic lives here,
// formatting lives in render, and only argument plumbing belongs in a
// frontend.
package ops

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/carledwards/go6asm/asm"
	"github.com/carledwards/go6asm/diag"
	"github.com/carledwards/go6asm/disasm"
	"github.com/carledwards/go6asm/prg"
	"github.com/carledwards/u64ctl/u64"
)

// MachineCommands are the parameterless machine control verbs accepted by
// Machine. reset/reboot/pause/resume/menu_button are non-destructive to
// storage; poweroff powers the whole Ultimate off.
var MachineCommands = []string{"reset", "reboot", "pause", "resume", "menu_button", "poweroff"}

// InfoResult is the device info plus the REST API version, as raw JSON text
// returned by the device (presentation is render's job).
type InfoResult struct {
	Info    string // raw JSON from /v1/info
	Version string // raw JSON from /v1/version, or an error note
}

// Info returns the device info and API version.
func Info(c *u64.Client) (InfoResult, error) {
	info, err := c.Info()
	if err != nil {
		return InfoResult{}, err
	}
	ver, verr := c.Version()
	if verr != nil {
		ver = fmt.Sprintf("(version unavailable: %v)", verr)
	}
	return InfoResult{Info: info, Version: ver}, nil
}

// ReadMemory reads length bytes starting at addr and returns the raw bytes.
func ReadMemory(c *u64.Client, addr uint16, length int) ([]byte, error) {
	return c.ReadMem(addr, length)
}

// Disassemble reads length bytes at addr and returns the decoded 6502
// instruction lines (origin-aware). Render them with render.Disasm.
func Disassemble(c *u64.Client, addr uint16, length int) ([]disasm.Line, error) {
	data, err := c.ReadMem(addr, length)
	if err != nil {
		return nil, err
	}
	return disasm.Disassemble(data, disasm.Options{Origin: addr}), nil
}

// WriteMemory writes data at addr and returns the number of bytes written.
// On error it reports how many bytes made it before the failure.
func WriteMemory(c *u64.Client, addr uint16, data []byte) (int, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("no bytes to write")
	}
	n, err := c.WriteMem(addr, data)
	if err != nil {
		return n, fmt.Errorf("wrote %d of %d bytes: %w", n, len(data), err)
	}
	return n, nil
}

// Machine issues a parameterless machine command (reset/reboot/pause/resume/
// menu_button/poweroff) and returns the raw device response.
func Machine(c *u64.Client, cmd string) (string, error) {
	cmd = strings.ToLower(strings.TrimSpace(cmd))
	if !slices.Contains(MachineCommands, cmd) {
		return "", fmt.Errorf("unknown command %q (want %s)", cmd, strings.Join(MachineCommands, "|"))
	}
	return c.MachineCommand(cmd)
}

// RunResult describes the outcome of loading/running a program.
type RunResult struct {
	Loaded   bool   // true = loaded only (not started)
	CodeLen  int    // program bytes, excluding the 2-byte load-address header
	LoadAddr uint16 // resolved load address
	Response string // trimmed device response
}

// Assemble assembles a single 6502 source file into a C64 .prg image
// (2-byte load-address header + code) via go6asm. origin is the load
// address used when the source contains no leading .org. It returns the
// .prg bytes and the resolved load address; assembly errors come back as a
// non-nil error with the diagnostics formatted in.
func Assemble(name string, source []byte, origin uint16) ([]byte, uint16, error) {
	r := asm.Assemble(asm.Input{
		Files:  []asm.SourceFile{{Name: name, Content: source}},
		Origin: origin,
	})
	if !r.Ok() {
		return nil, 0, fmt.Errorf("assembly failed:\n%s", formatDiags(r.Errors))
	}
	return prg.Wrap(r.Origin, r.Image), r.Origin, nil
}

// RunSource assembles source and uploads it to the device. When load is
// true the program is loaded into memory but not started (load_prg);
// otherwise it is loaded and run (run_prg).
func RunSource(c *u64.Client, name string, source []byte, origin uint16, load bool) (RunResult, error) {
	prgBytes, loadAddr, err := Assemble(name, source, origin)
	if err != nil {
		return RunResult{}, err
	}
	return RunPRG(c, prgBytes, loadAddr, load)
}

// RunPRG uploads a prebuilt .prg image (load-address header + code). load
// chooses load-only vs. load-and-run.
func RunPRG(c *u64.Client, prgBytes []byte, loadAddr uint16, load bool) (RunResult, error) {
	codeLen := max(len(prgBytes)-2, 0) // minus the 2-byte load-address header
	var resp string
	var err error
	if load {
		resp, err = c.LoadPRG(prgBytes)
	} else {
		resp, err = c.RunPRG(prgBytes)
	}
	if err != nil {
		return RunResult{}, err
	}
	return RunResult{Loaded: load, CodeLen: codeLen, LoadAddr: loadAddr, Response: strings.TrimSpace(resp)}, nil
}

// PrgLoadAddr reads the load address from a prebuilt .prg's 2-byte header.
func PrgLoadAddr(prgBytes []byte) (uint16, bool) {
	return prg.LoadAddr(prgBytes)
}

// RunCRT uploads a prebuilt .crt cartridge image and starts the machine with
// it active. It returns the trimmed device response.
func RunCRT(c *u64.Client, crt []byte) (string, error) {
	if len(crt) == 0 {
		return "", fmt.Errorf("empty cartridge image")
	}
	resp, err := c.RunCRT(crt)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(resp), nil
}

// formatDiags renders go6asm diagnostics for an assembly-error message.
// Source positions are omitted (the assembler owns the FileSet); code +
// message + hint is enough to locate most problems.
func formatDiags(ds []diag.Diagnostic) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "  %s: %s", d.Code, d.Message)
		if d.Hint != "" {
			fmt.Fprintf(&b, " (%s)", d.Hint)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// --- shared input parsing ---

// ParseAddr parses an address. Hexadecimal must carry an explicit $ or 0x
// prefix ($C000, 0xC000); an unprefixed number is always decimal (49152).
// This avoids the ambiguity where a bare token like "0340" could be read as
// either hex or decimal. The result is truncated to the 16-bit address space.
func ParseAddr(s string) (uint16, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("empty address")
	}
	base := 10
	switch {
	case strings.HasPrefix(s, "$"):
		s, base = s[1:], 16
	case strings.HasPrefix(s, "0x"), strings.HasPrefix(s, "0X"):
		s, base = s[2:], 16
	}
	v, err := strconv.ParseUint(s, base, 32)
	if err != nil {
		return 0, fmt.Errorf("invalid address %q (hex needs a $ or 0x prefix): %w", s, err)
	}
	return uint16(v), nil
}

// ParseHexBytes decodes a loose hex byte string into bytes. It accepts
// space/comma/newline separators and per-token $ or 0x prefixes. With
// separators each token must be a full byte (1-2 hex digits); without any
// separators the string is treated as a contiguous even-length hex run.
func ParseHexBytes(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, fmt.Errorf("empty data")
	}
	fields := strings.FieldsFunc(s, func(r rune) bool {
		return r == ' ' || r == ',' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) == 1 {
		tok := stripHexPrefix(fields[0])
		if len(tok)%2 != 0 {
			return nil, fmt.Errorf("hex string %q has an odd number of digits", tok)
		}
		out, err := hex.DecodeString(tok)
		if err != nil {
			return nil, fmt.Errorf("invalid hex %q: %w", fields[0], err)
		}
		return out, nil
	}
	out := make([]byte, 0, len(fields))
	for _, f := range fields {
		tok := stripHexPrefix(f)
		if len(tok) == 0 || len(tok) > 2 {
			return nil, fmt.Errorf("invalid byte token %q (want 1-2 hex digits)", f)
		}
		v, err := strconv.ParseUint(tok, 16, 8)
		if err != nil {
			return nil, fmt.Errorf("invalid byte token %q: %w", f, err)
		}
		out = append(out, byte(v))
	}
	return out, nil
}

func stripHexPrefix(s string) string {
	switch {
	case strings.HasPrefix(s, "$"):
		return s[1:]
	case strings.HasPrefix(s, "0x"), strings.HasPrefix(s, "0X"):
		return s[2:]
	}
	return s
}
