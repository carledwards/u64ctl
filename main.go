// Command u64ctl is a control tool for the Ultimate 64.
// It has two faces over one shared core (internal/ops):
//
//   - a CLI for interactive/scripted use — read and disassemble memory,
//     write bytes, query info, control the machine;
//   - an MCP server (the `mcp` subcommand) that exposes the same operations
//     to an MCP host such as Claude over a Streamable HTTP transport.
//
// The device is selected with -host (or the U64_HOST env var) and an
// optional -password (or U64_PASSWORD).
//
//	u64ctl info -host 192.168.1.64
//	u64ctl read 0xC000 64
//	u64ctl mcp -host 192.168.1.64
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/carledwards/u64ctl/internal/mcpserver"
	"github.com/carledwards/u64ctl/internal/tools"
	"github.com/carledwards/u64ctl/ops"
	"github.com/carledwards/u64ctl/render"
	"github.com/carledwards/u64ctl/u64"
)

// mcpName is the name suggested in the MCP connect/cleanup commands. Keep
// the add and remove hints in sync by sourcing both from here.
const mcpName = "ultimate64"

const version = "0.1.0"

func main() {
	log.SetFlags(0)
	log.SetPrefix("u64ctl: ")

	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	cmd, args := os.Args[1], os.Args[2:]

	var err error
	switch cmd {
	case "info":
		err = cmdInfo(args)
	case "read", "dump":
		err = cmdRead(args)
	case "dis", "disasm":
		err = cmdDis(args)
	case "write":
		err = cmdWrite(args)
	case "asm":
		err = cmdAsm(args)
	case "run":
		err = cmdRun(args)
	case "type":
		err = cmdType(args)
	case "stop":
		err = cmdStop(args)
	case "screen":
		err = cmdScreen(args)
	case "reset", "reboot", "pause", "resume", "poweroff":
		err = cmdMachine(cmd, args)
	case "menu":
		err = cmdMachine("menu_button", args)
	case "mcp", "serve":
		err = cmdMCP(args)
	case "help", "-h", "--help":
		usage()
		return
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
	if err != nil {
		log.Fatal(err)
	}
}

func usage() {
	fmt.Fprint(os.Stderr, `u64ctl — Ultimate 64 control CLI + MCP server

Usage:
  u64ctl <command> [flags] [args]

Commands:
  info                       show device info and API version
  read  <addr> [len]         read memory as a hex dump (default 256 bytes)
  dis   <addr> [len]         disassemble memory (default 64 bytes)
  write <addr> <hex...>      write hex bytes to memory
  asm   <file.s>             assemble locally to a .prg (no device needed)
  run   <file.s|.prg|.crt|.bin|.t64>  assemble/wrap/extract (if needed), upload, and run
  type  <text>               inject text into the keyboard buffer ({enter} = RETURN)
  stop                       send RUN/STOP to break a running BASIC program
  screen                     read the 40x25 text screen and print it as text
  reset | reboot | pause | resume | menu | poweroff    machine control
  mcp                        run as an MCP server (Streamable HTTP)

Device selection (all commands):
  -host <ip>        Ultimate 64 host, or set U64_HOST
  -password <pw>    X-Password, or set U64_PASSWORD

Hex addresses need a $ or 0x prefix ($C000, 0xC000); an unprefixed number is decimal.

Examples:
  U64_HOST=192.168.1.64 u64ctl info
  u64ctl read  -host 192.168.1.64 0xC000 64
  u64ctl write -host 192.168.1.64 0xC000 "A9 00 8D 20 D0"
  u64ctl asm   hello.s -o hello.prg
  u64ctl run   -host 192.168.1.64 hello.s
  u64ctl mcp   -host 192.168.1.64
`)
}

// clientFlags registers -host/-password/-v on fs and returns a builder that
// resolves them (with env fallback) into a client, plus the verbose flag.
// When verbose is set the client traces every HTTP request URL to stderr.
func clientFlags(fs *flag.FlagSet) (func() (*u64.Client, error), *bool) {
	host := fs.String("host", "", "Ultimate 64 host (IP or hostname), or U64_HOST")
	password := fs.String("password", "", "optional X-Password, or U64_PASSWORD")
	verbose := fs.Bool("v", false, "verbose: log each HTTP request to the device")
	broker := fs.String("broker", os.Getenv("U64_BROKER"), "u64shell broker host:port to route through (default localhost:8064 when running)")
	direct := fs.Bool("direct", false, "ignore any running broker; talk to the Ultimate 64 directly")
	build := func() (*u64.Client, error) {
		h := normalizeHost(*host)
		if h == "" {
			h = normalizeHost(os.Getenv("U64_HOST"))
		}
		p := *password
		if p == "" {
			p = os.Getenv("U64_PASSWORD")
		}

		// Prefer a running u64shell broker: it serializes device access across
		// every tool (web UI, MCP, CLI), and the Ultimate can't take concurrent
		// requests. Use it when reachable and bridging the same device (or when
		// no -host was given — then the broker tells us which device).
		if !*direct {
			b := *broker
			if b == "" {
				b = "localhost:8064"
			}
			if dev, ok := detectBroker(b); ok && (h == "" || strings.EqualFold(dev, h)) {
				cl := u64.NewURL("http://"+b+"/u64", "")
				traceClient(cl, *verbose)
				return cl, nil
			}
		}

		if h == "" {
			return nil, fmt.Errorf("no device host: pass -host <ip> or set U64_HOST")
		}
		cl := u64.New(h, p)
		traceClient(cl, *verbose)
		return cl, nil
	}
	return build, verbose
}

// normalizeHost strips an http:// scheme and trailing slash so a -host value
// compares cleanly with a broker's reported device.
func normalizeHost(h string) string {
	return strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(h), "http://"), "/")
}

// detectBroker probes a u64shell broker's /healthz and returns the device it
// bridges. Fast-fails (short timeout) so a missing broker doesn't stall.
func detectBroker(hostPort string) (device string, ok bool) {
	cl := &http.Client{Timeout: 400 * time.Millisecond}
	resp, err := cl.Get("http://" + hostPort + "/healthz")
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", false
	}
	var h struct{ Service, Device string }
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil || h.Service != "u64shell" {
		return "", false
	}
	return h.Device, true
}

// traceClient installs the verbose request tracer when verbose is set.
func traceClient(cl *u64.Client, verbose bool) {
	if !verbose {
		return
	}
	cl.Trace = func(method, url string, status int, err error) {
		if err != nil {
			log.Printf("%s %s -> error: %v", method, url, err)
		} else {
			log.Printf("%s %s -> %d", method, url, status)
		}
	}
}

func cmdInfo(args []string) error {
	fs := flag.NewFlagSet("info", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	_ = parseFlags(fs, args)
	c, err := getClient()
	if err != nil {
		return err
	}
	info, err := ops.Info(c)
	if err != nil {
		return err
	}
	fmt.Println(render.Info(info))
	return nil
}

func cmdRead(args []string) error {
	fs := flag.NewFlagSet("read", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	length := fs.Int("len", 256, "number of bytes to read")
	addr, n, err := addrLen(parseFlags(fs, args), *length, "read")
	if err != nil {
		return err
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	data, err := ops.ReadMemory(c, addr, n)
	if err != nil {
		return err
	}
	fmt.Print(render.HexDump(addr, data))
	return nil
}

func cmdDis(args []string) error {
	fs := flag.NewFlagSet("dis", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	length := fs.Int("len", 64, "number of bytes to disassemble")
	addr, n, err := addrLen(parseFlags(fs, args), *length, "dis")
	if err != nil {
		return err
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	lines, err := ops.Disassemble(c, addr, n)
	if err != nil {
		return err
	}
	fmt.Print(render.Disasm(lines))
	return nil
}

func cmdWrite(args []string) error {
	fs := flag.NewFlagSet("write", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	rest := parseFlags(fs, args)
	if len(rest) < 2 {
		return fmt.Errorf("usage: u64ctl write <addr> <hex bytes...>")
	}
	addr, err := ops.ParseAddr(rest[0])
	if err != nil {
		return err
	}
	data, err := ops.ParseHexBytes(strings.Join(rest[1:], " "))
	if err != nil {
		return err
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	n, err := ops.WriteMemory(c, addr, data)
	if err != nil {
		return err
	}
	fmt.Println(render.Write(addr, n))
	return nil
}

func cmdAsm(args []string) error {
	fs := flag.NewFlagSet("asm", flag.ExitOnError)
	org := fs.String("org", "0x0801", "load address used when the source has no .org")
	out := fs.String("o", "", "output .prg path (default: source name with .prg)")
	rest := parseFlags(fs, args)
	if len(rest) < 1 {
		return fmt.Errorf("usage: u64ctl asm [-org addr] [-o out.prg] <file.s>")
	}
	path := rest[0]
	src, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	origin, err := ops.ParseAddr(*org)
	if err != nil {
		return err
	}
	prgBytes, addr, err := ops.Assemble(filepath.Base(path), src, origin)
	if err != nil {
		return err
	}
	dst := *out
	if dst == "" {
		dst = strings.TrimSuffix(path, filepath.Ext(path)) + ".prg"
	}
	if err := os.WriteFile(dst, prgBytes, 0o644); err != nil {
		return err
	}
	fmt.Printf("assembled %d bytes (load $%04X) -> %s\n", len(prgBytes)-2, addr, dst)
	return nil
}

func cmdRun(args []string) error {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	org := fs.String("org", "0x0801", "load address used when the source has no .org")
	loadOnly := fs.Bool("load", false, "load into memory but do not run")
	cartMode := fs.String("cart-mode", "auto", "raw-ROM cartridge mapping: auto|ultimax8k|std8k|std16k")
	entry := fs.Int("entry", 0, "which program to run from a multi-program .t64 (0-based)")
	rest := parseFlags(fs, args)
	if len(rest) < 1 {
		return fmt.Errorf("usage: u64ctl run [-org addr] [-load] [-cart-mode m] [-entry n] <file.s|.prg|.crt|.bin|.t64>")
	}
	path := rest[0]
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	ext := strings.ToLower(filepath.Ext(path))
	// A real .crt — by extension or by its own signature — is mounted as-is.
	if ext == ".crt" || ops.IsCRT(data) {
		resp, err := ops.RunCRT(c, data)
		if err != nil {
			return err
		}
		fmt.Printf("started cartridge (%d bytes): %s\n", len(data), resp)
		return nil
	}
	// A raw ROM image (.bin/.rom) is wrapped in a .crt, then mounted. The
	// mapping is auto-detected from size + reset vector unless -cart-mode forces it.
	if ext == ".bin" || ext == ".rom" {
		crt, info, err := ops.WrapROMAsCRT(data, *cartMode)
		if err != nil {
			return err
		}
		resp, err := ops.RunCRT(c, crt)
		if err != nil {
			return err
		}
		fmt.Printf("wrapped %d-byte ROM as %s cartridge (load $%04X, EXROM=%d GAME=%d) and started: %s\n",
			info.Size, info.Mode, info.Load, info.EXROM, info.GAME, resp)
		return nil
	}
	// A .t64 tape image is a container of programs; extract one and run it as
	// a .prg (the data carries no load header, so the entry re-attaches it).
	if ext == ".t64" || ops.IsT64(data) {
		entries, err := ops.ParseT64(data)
		if err != nil {
			return err
		}
		if *entry < 0 || *entry >= len(entries) {
			names := make([]string, len(entries))
			for i, e := range entries {
				names[i] = fmt.Sprintf("  %d: %q ($%04X, %d bytes)", i, e.Name, e.Start, e.Size())
			}
			return fmt.Errorf("entry %d out of range; %d program(s) in %s:\n%s",
				*entry, len(entries), filepath.Base(path), strings.Join(names, "\n"))
		}
		e := entries[*entry]
		res, err := ops.RunPRG(c, e.PRG(), e.Start, *loadOnly)
		if err != nil {
			return err
		}
		fmt.Printf("%s  (from %s entry %d: %q)\n", render.Run(res), filepath.Base(path), *entry, e.Name)
		return nil
	}
	// A prebuilt .prg is uploaded as-is; anything else is assembled first.
	if strings.EqualFold(filepath.Ext(path), ".prg") {
		addr, _ := ops.PrgLoadAddr(data)
		res, err := ops.RunPRG(c, data, addr, *loadOnly)
		if err != nil {
			return err
		}
		fmt.Println(render.Run(res))
		return nil
	}
	origin, err := ops.ParseAddr(*org)
	if err != nil {
		return err
	}
	res, err := ops.RunSource(c, filepath.Base(path), data, origin, *loadOnly)
	if err != nil {
		return err
	}
	fmt.Println(render.Run(res))
	return nil
}

func cmdType(args []string) error {
	fs := flag.NewFlagSet("type", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	rest := parseFlags(fs, args)
	if len(rest) < 1 {
		return fmt.Errorf("usage: u64ctl type <text>   ({enter} = RETURN)")
	}
	// CLI convenience: a {enter}/{return} token stands in for a hard-to-type
	// newline; ops.TypeText turns newlines into RETURN ($0D).
	text := strings.Join(rest, " ")
	for _, tok := range []string{"{enter}", "{return}", "{cr}"} {
		text = strings.ReplaceAll(text, tok, "\n")
	}
	c, err := getClient()
	if err != nil {
		return err
	}
	n, err := ops.TypeText(c, text)
	if err != nil {
		return err
	}
	fmt.Printf("typed %d character(s)\n", n)
	return nil
}

func cmdStop(args []string) error {
	fs := flag.NewFlagSet("stop", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	_ = parseFlags(fs, args)
	c, err := getClient()
	if err != nil {
		return err
	}
	if err := ops.Stop(c); err != nil {
		return err
	}
	fmt.Println("sent RUN/STOP")
	return nil
}

func cmdScreen(args []string) error {
	fs := flag.NewFlagSet("screen", flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	_ = parseFlags(fs, args)
	c, err := getClient()
	if err != nil {
		return err
	}
	scr, err := ops.ReadScreen(c)
	if err != nil {
		return err
	}
	fmt.Print(render.Screen(scr))
	return nil
}

func cmdMachine(cmd string, args []string) error {
	fs := flag.NewFlagSet(cmd, flag.ExitOnError)
	getClient, _ := clientFlags(fs)
	_ = parseFlags(fs, args)
	c, err := getClient()
	if err != nil {
		return err
	}
	resp, err := ops.Machine(c, cmd)
	if err != nil {
		return err
	}
	fmt.Println(render.Machine(cmd, resp))
	return nil
}

// parseFlags parses fs while allowing flags and positional arguments to be
// interspersed (Go's flag package otherwise stops at the first positional,
// silently dropping any flags that follow it). It returns the positionals
// in order. The flagset is ExitOnError, so a bad flag exits the process.
func parseFlags(fs *flag.FlagSet, args []string) []string {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return positional
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional
		}
		positional = append(positional, rest[0])
		args = rest[1:]
	}
}

// addrLen parses the shared "<addr> [len]" positional form. A positional
// length overrides the -len flag default.
func addrLen(rest []string, def int, name string) (uint16, int, error) {
	if len(rest) < 1 {
		return 0, 0, fmt.Errorf("usage: u64ctl %s <addr> [len]", name)
	}
	addr, err := ops.ParseAddr(rest[0])
	if err != nil {
		return 0, 0, err
	}
	n := def
	if len(rest) >= 2 {
		v, err := strconv.Atoi(rest[1])
		if err != nil {
			return 0, 0, fmt.Errorf("invalid length %q: %w", rest[1], err)
		}
		n = v
	}
	return addr, n, nil
}

func cmdMCP(args []string) error {
	fs := flag.NewFlagSet("mcp", flag.ExitOnError)
	getClient, verbose := clientFlags(fs)
	addr := fs.String("addr", ":8080", "listen address for the MCP HTTP transport")
	path := fs.String("path", "/mcp", "HTTP path for the MCP endpoint")
	_ = parseFlags(fs, args)

	c, err := getClient()
	if err != nil {
		return err
	}
	if !strings.HasPrefix(*path, "/") {
		*path = "/" + *path
	}

	// Switch to daemon-style logging (timestamps) for the long-lived server.
	log.SetPrefix("u64ctl ")
	log.SetFlags(log.Ltime)

	srv := mcpserver.New("u64ctl", version)
	srv.Verbose = *verbose
	tools.Register(srv, c)

	url := endpointURL(*addr, *path)
	log.Printf("u64ctl %s — MCP (Streamable HTTP) at %s -> Ultimate 64 at %s", version, url, c.BaseURL)
	log.Print("connect from Claude Code:")
	log.Printf("    claude mcp add --transport http %s %s", mcpName, url)

	// Run the server; surface a fatal listen error on a channel so it
	// competes with Ctrl+C for which path ends the program.
	srvErr := make(chan error, 1)
	go func() { srvErr <- srv.ListenAndServe(*addr, *path) }()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	select {
	case err := <-srvErr:
		return fmt.Errorf("server error: %w", err)
	case s := <-sig:
		log.Printf("received %s — shutting down", s)
		log.Print("to remove this server from Claude Code, run:")
		log.Printf("    claude mcp remove %s", mcpName)
	}
	return nil
}

// endpointURL builds the http URL a client should connect to, turning a
// bare/wildcard listen address (":8080", "0.0.0.0:8080") into a usable
// localhost URL for the copy-paste connect command.
func endpointURL(addr, path string) string {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		host, port = "", strings.TrimPrefix(addr, ":")
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "localhost"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return fmt.Sprintf("http://%s:%s%s", host, port, path)
}
