//go:build js && wasm

// Command u64wasm compiles the u64ctl core to a WebAssembly module that
// exposes the device operations to JavaScript. It is a third face over the
// same shared core as the CLI and MCP server (the ops and render packages),
// proving the core is wrapper-agnostic: Go's net/http maps to the browser
// fetch API on js/wasm, so a page can drive an Ultimate 64 directly with no
// extra Go server.
//
// Build:
//
//	GOOS=js GOARCH=wasm go build -o bin/u64.wasm ./cmd/u64wasm
//
// Host page: load the Go runtime's wasm_exec.js, instantiate bin/u64.wasm,
// then the API appears on globalThis.u64ctl. Every method takes (host,
// password, ...) and returns a Promise resolving to a parsed JS object (or
// rejecting with an Error). Example:
//
//	const screen = await u64ctl.readScreen("192.168.1.64", "");
//	console.log(screen.text);
//
// CORS applies at runtime: the page must be same-origin with the device or
// the device must send permissive CORS headers. This is a runtime concern,
// not a build one.
package main

import (
	"encoding/json"
	"fmt"
	"syscall/js"

	"github.com/carledwards/u64ctl/ops"
	"github.com/carledwards/u64ctl/render"
	"github.com/carledwards/u64ctl/u64"
)

func main() {
	api := map[string]any{
		"readMemory":  js.FuncOf(readMemory),
		"writeMemory": js.FuncOf(writeMemory),
		"disassemble": js.FuncOf(disassemble),
		"info":        js.FuncOf(info),
		"machine":     js.FuncOf(machine),
		"typeText":    js.FuncOf(typeText),
		"stop":        js.FuncOf(stop),
		"readScreen":  js.FuncOf(readScreen),
		"runSource":   js.FuncOf(runSource),
	}
	js.Global().Set("u64ctl", js.ValueOf(api))
	select {} // keep the runtime alive to service async callbacks
}

// client builds a device client from the leading (host, password) arguments.
func client(args []js.Value) *u64.Client {
	return u64.New(args[0].String(), args[1].String())
}

// promise wraps fn in a JS Promise: fn runs on a goroutine (so it can do
// blocking fetch without freezing the JS event loop), then resolves with the
// value or rejects with an Error. Panics (e.g. missing arguments) become
// rejections rather than crashing the module.
func promise(fn func() (any, error)) any {
	executor := js.FuncOf(func(_ js.Value, p []js.Value) any {
		resolve, reject := p[0], p[1]
		go func() {
			defer func() {
				if r := recover(); r != nil {
					reject.Invoke(jsError(fmt.Sprintf("%v", r)))
				}
			}()
			v, err := fn()
			if err != nil {
				reject.Invoke(jsError(err.Error()))
				return
			}
			resolve.Invoke(toJS(v))
		}()
		return nil
	})
	return js.Global().Get("Promise").New(executor)
}

func jsError(msg string) js.Value { return js.Global().Get("Error").New(msg) }

// toJS converts any JSON-serializable Go value into a real JS value by
// round-tripping through JSON.parse — robust for structs, slices and maps
// that js.ValueOf would otherwise reject.
func toJS(v any) js.Value {
	b, err := json.Marshal(v)
	if err != nil {
		return jsError(err.Error())
	}
	return js.Global().Get("JSON").Call("parse", string(b))
}

func readMemory(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		addr, err := ops.ParseAddr(args[2].String())
		if err != nil {
			return nil, err
		}
		data, err := ops.ReadMemory(client(args), addr, args[3].Int())
		if err != nil {
			return nil, err
		}
		bytes := make([]int, len(data))
		for i, b := range data {
			bytes[i] = int(b)
		}
		return map[string]any{
			"address": int(addr),
			"length":  len(data),
			"bytes":   bytes,
			"hexdump": render.HexDump(addr, data),
		}, nil
	})
}

func writeMemory(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		addr, err := ops.ParseAddr(args[2].String())
		if err != nil {
			return nil, err
		}
		data, err := ops.ParseHexBytes(args[3].String())
		if err != nil {
			return nil, err
		}
		n, err := ops.WriteMemory(client(args), addr, data)
		if err != nil {
			return nil, err
		}
		return map[string]any{"written": n, "message": render.Write(addr, n)}, nil
	})
}

func disassemble(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		addr, err := ops.ParseAddr(args[2].String())
		if err != nil {
			return nil, err
		}
		lines, err := ops.Disassemble(client(args), addr, args[3].Int())
		if err != nil {
			return nil, err
		}
		return map[string]any{"address": int(addr), "listing": render.Disasm(lines)}, nil
	})
}

func info(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		r, err := ops.Info(client(args))
		if err != nil {
			return nil, err
		}
		return map[string]any{"info": r.Info, "version": r.Version, "text": render.Info(r)}, nil
	})
}

func machine(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		cmd := args[2].String()
		resp, err := ops.Machine(client(args), cmd)
		if err != nil {
			return nil, err
		}
		return map[string]any{"response": resp, "text": render.Machine(cmd, resp)}, nil
	})
}

func typeText(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		n, err := ops.TypeText(client(args), args[2].String())
		if err != nil {
			return nil, err
		}
		return map[string]any{"typed": n}, nil
	})
}

func stop(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		if err := ops.Stop(client(args)); err != nil {
			return nil, err
		}
		return map[string]any{"ok": true}, nil
	})
}

func readScreen(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		scr, err := ops.ReadScreen(client(args))
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"base":  int(scr.Base),
			"cols":  scr.Cols,
			"lines": scr.Lines,
			"text":  render.Screen(scr),
		}, nil
	})
}

func runSource(_ js.Value, args []js.Value) any {
	return promise(func() (any, error) {
		origin := uint16(0x0801)
		if s := args[3].String(); s != "" {
			a, err := ops.ParseAddr(s)
			if err != nil {
				return nil, err
			}
			origin = a
		}
		res, err := ops.RunSource(client(args), "source.s", []byte(args[2].String()), origin, args[4].Bool())
		if err != nil {
			return nil, err
		}
		return map[string]any{
			"loadAddr": int(res.LoadAddr),
			"codeLen":  res.CodeLen,
			"response": res.Response,
			"text":     render.Run(res),
		}, nil
	})
}
