// Package tools registers the Ultimate 64 MCP tools onto an mcpserver.
// Each tool is a thin adapter: parse the model-supplied arguments, call the
// shared ops layer, and return its text result. All real logic (device
// calls, formatting, address/hex parsing) lives in internal/ops so the CLI
// and the MCP server stay behaviourally identical.
package tools

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/carledwards/u64ctl/internal/mcpserver"
	"github.com/carledwards/u64ctl/ops"
	"github.com/carledwards/u64ctl/render"
	"github.com/carledwards/u64ctl/u64"
)

// Register wires every tool onto s, backed by client c.
func Register(s *mcpserver.Server, c *u64.Client) {
	s.Register(infoTool(c))
	s.Register(readMemTool(c))
	s.Register(writeMemTool(c))
	s.Register(disassembleTool(c))
	s.Register(runSourceTool(c))
	s.Register(typeTextTool(c))
	s.Register(stopTool(c))
	s.Register(readScreenTool(c))
	s.Register(machineTool(c))
}

func infoTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_info",
		Description: "Get the Ultimate 64 device info and API version: product name, firmware/FPGA/core versions, hostname, unique ID, and the REST API version.",
		Handler: func(args map[string]any) (string, error) {
			info, err := ops.Info(c)
			if err != nil {
				return "", err
			}
			return render.Info(info), nil
		},
	}
}

func readMemTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_read_memory",
		Description: "Read a region of the Ultimate 64's memory and return an annotated hex dump. Address is decimal unless prefixed for hex ($C000 or 0xC000). Length defaults to 256, max 65536.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address": map[string]any{"type": "string", "description": "Start address, e.g. $C000, 0xC000, or 49152."},
				"length":  map[string]any{"type": "integer", "description": "Number of bytes to read (default 256).", "minimum": 1, "maximum": 65536},
			},
			"required": []any{"address"},
		},
		Handler: func(args map[string]any) (string, error) {
			addr, err := argAddr(args, "address")
			if err != nil {
				return "", err
			}
			data, err := ops.ReadMemory(c, addr, argInt(args, "length", 256))
			if err != nil {
				return "", err
			}
			return render.HexDump(addr, data), nil
		},
	}
}

func writeMemTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_write_memory",
		Description: "Write bytes into the Ultimate 64's memory. This MUTATES the running machine. address is decimal unless prefixed for hex ($C000 or 0xC000). data is a hex byte string: spaces, commas, $ and 0x prefixes are all tolerated, e.g. \"A9 00 8D 20 D0\" or \"a9008d20d0\". Writes longer than 128 bytes are split into multiple device calls automatically.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address": map[string]any{"type": "string", "description": "Start address to write to, e.g. $C000."},
				"data":    map[string]any{"type": "string", "description": "Bytes to write, as hex (e.g. \"A9 00 8D\")."},
			},
			"required": []any{"address", "data"},
		},
		Handler: func(args map[string]any) (string, error) {
			addr, err := argAddr(args, "address")
			if err != nil {
				return "", err
			}
			raw, ok := args["data"]
			if !ok {
				return "", fmt.Errorf("missing required argument \"data\"")
			}
			data, err := ops.ParseHexBytes(fmt.Sprintf("%v", raw))
			if err != nil {
				return "", err
			}
			n, err := ops.WriteMemory(c, addr, data)
			if err != nil {
				return "", err
			}
			return render.Write(addr, n), nil
		},
	}
}

func disassembleTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_disassemble",
		Description: "Read memory from the Ultimate 64 and disassemble it as 6502 machine code (via go6asm). Returns an annotated listing with addresses, raw bytes, and decoded instructions. Address may be hex or decimal; length defaults to 64, max 4096.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"address": map[string]any{"type": "string", "description": "Start address to disassemble, e.g. $C000."},
				"length":  map[string]any{"type": "integer", "description": "Number of bytes to read and decode (default 64).", "minimum": 1, "maximum": 4096},
			},
			"required": []any{"address"},
		},
		Handler: func(args map[string]any) (string, error) {
			addr, err := argAddr(args, "address")
			if err != nil {
				return "", err
			}
			lines, err := ops.Disassemble(c, addr, argInt(args, "length", 64))
			if err != nil {
				return "", err
			}
			return render.Disasm(lines), nil
		},
	}
}

func runSourceTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_run_source",
		Description: "Assemble 6502 source (ca65-compatible syntax, via go6asm) and run it on the Ultimate 64. This MUTATES the running machine. The source is assembled to a C64 .prg and uploaded; by default it is loaded and run. Provide a .org in the source for the load address, or set origin (default $0801, the standard C64 load address). Set load_only=true to load without running.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"source":    map[string]any{"type": "string", "description": "6502 assembly source text."},
				"origin":    map[string]any{"type": "string", "description": "Load address when the source has no .org (default $0801)."},
				"load_only": map[string]any{"type": "boolean", "description": "Load into memory but do not run (default false)."},
			},
			"required": []any{"source"},
		},
		Handler: func(args map[string]any) (string, error) {
			src, _ := args["source"].(string)
			if strings.TrimSpace(src) == "" {
				return "", fmt.Errorf("missing required argument \"source\"")
			}
			origin := uint16(0x0801)
			if raw, ok := args["origin"]; ok {
				a, err := ops.ParseAddr(strings.TrimSpace(fmt.Sprintf("%v", raw)))
				if err != nil {
					return "", err
				}
				origin = a
			}
			loadOnly, _ := args["load_only"].(bool)
			res, err := ops.RunSource(c, "source.s", []byte(src), origin, loadOnly)
			if err != nil {
				return "", err
			}
			return render.Run(res), nil
		},
	}
}

func typeTextTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name: "u64_type_text",
		Description: "Type text into the Ultimate 64 as if entered at the keyboard (injects into the keyboard buffer). This MUTATES the running machine. Use \"\\n\" for RETURN — e.g. \"RUN\\n\" to type RUN and press return. Letters, digits, space, and basic punctuation are supported. The machine must be running normally (at a READY prompt or a program reading the keyboard). Text longer than the 10-byte buffer is sent in chunks as the KERNAL consumes it.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"text": map[string]any{"type": "string", "description": "Text to type. \"\\n\" or \"\\r\" becomes RETURN."},
			},
			"required": []any{"text"},
		},
		Handler: func(args map[string]any) (string, error) {
			text, ok := args["text"].(string)
			if !ok {
				return "", fmt.Errorf("missing required argument \"text\"")
			}
			n, err := ops.TypeText(c, text)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("typed %d character(s)", n), nil
		},
	}
}

func stopTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_stop",
		Description: "Send the RUN/STOP (BREAK) signal to interrupt a running BASIC program, by setting the KERNAL STOP flag. This MUTATES the running machine. Equivalent to pressing RUN/STOP on the C64. Does not affect machine-language programs that don't poll the STOP key.",
		Handler: func(args map[string]any) (string, error) {
			if err := ops.Stop(c); err != nil {
				return "", err
			}
			return "sent RUN/STOP", nil
		},
	}
}

func readScreenTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name:        "u64_read_screen",
		Description: "Read the Ultimate 64's 40x25 text screen RAM ($0400) and return it decoded to text, one line per screen row. Works over WiFi/API (no video stream needed). Reverse-video is ignored; graphics characters render as '.'. Assumes the standard screen location.",
		Handler: func(args map[string]any) (string, error) {
			scr, err := ops.ReadScreen(c)
			if err != nil {
				return "", err
			}
			return render.Screen(scr), nil
		},
	}
}

func machineTool(c *u64.Client) mcpserver.Tool {
	return mcpserver.Tool{
		Name: "u64_machine_control",
		Description: "Control the running Ultimate 64. None of these erase storage " +
			"(files, mounted disks, or flash). Choose command:\n" +
			"- reset: a CPU/hardware reset, exactly like pressing the C64 reset button. " +
			"Cold-starts the KERNAL and BASIC and ENDS the currently running program. " +
			"It does NOT zero RAM and does NOT touch disks or flash — but unsaved work in " +
			"the running program is effectively lost (BASIC does an implicit NEW).\n" +
			"- reboot: reload the active cartridge and restart the machine. Deeper than reset " +
			"— effectively power-cycles the C64 side and re-applies the cartridge — but is not " +
			"a literal power off/on of the whole Ultimate.\n" +
			"- pause: freeze the CPU via DMA WITHOUT losing state (non-destructive). Use this " +
			"before inspecting memory if a program is running and you don't want to disturb it.\n" +
			"- resume: continue execution after a pause.\n" +
			"- menu_button: open the Ultimate menu (like briefly pressing the Multi/menu button); does not reset the C64.\n" +
			"- poweroff: power the entire Ultimate device OFF. The machine becomes unreachable until physically powered back on — use with care.\n" +
			"To look at a running program safely, pause then resume — do not reset/reboot.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"command": map[string]any{
					"type": "string",
					"description": "reset = CPU reset (reset button; ends running program, no wipe); " +
						"reboot = reload cartridge & restart (≈ C64 power-cycle); " +
						"pause = freeze CPU, no state lost; resume = continue after pause; " +
						"menu_button = open the Ultimate menu; poweroff = power the whole device OFF (becomes unreachable).",
					"enum": toAny(ops.MachineCommands),
				},
			},
			"required": []any{"command"},
		},
		Handler: func(args map[string]any) (string, error) {
			cmd, _ := args["command"].(string)
			resp, err := ops.Machine(c, cmd)
			if err != nil {
				return "", err
			}
			return render.Machine(cmd, resp), nil
		},
	}
}

// --- MCP argument plumbing (JSON values -> typed) ---

// argAddr pulls a string-ish address argument and parses it via ops.
func argAddr(args map[string]any, key string) (uint16, error) {
	raw, ok := args[key]
	if !ok {
		return 0, fmt.Errorf("missing required argument %q", key)
	}
	return ops.ParseAddr(strings.TrimSpace(fmt.Sprintf("%v", raw)))
}

// argInt reads an integer argument, tolerating JSON's float64 numbers and
// string-encoded values, falling back to def.
func argInt(args map[string]any, key string, def int) int {
	v, ok := args[key]
	if !ok {
		return def
	}
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case string:
		if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
			return i
		}
	}
	return def
}

// toAny widens a []string to []any for JSON-schema enum fields.
func toAny(ss []string) []any {
	out := make([]any, len(ss))
	for i, s := range ss {
		out[i] = s
	}
	return out
}
