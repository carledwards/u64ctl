# u64ctl build targets.

GO   ?= go
BIN  ?= bin
OUT  ?= $(BIN)/u64ctl

# Runtime defaults for `make run` (the MCP daemon). Override on the command
# line, e.g. make run HOST=192.168.1.64 ADDR=:9090
HOST ?=
ADDR ?= :8080
PATH_ ?= /mcp

.PHONY: all build wasm install test vet fmt tidy run smoke clean

all: vet test build

build:
	@mkdir -p $(BIN)
	$(GO) build -o $(OUT) .

# Cross-compile the core to a WebAssembly library (the third face over the
# shared core). The API lands on globalThis.u64ctl; a host page also needs
# the Go runtime loader (wasm_exec.js), copied below.
wasm:
	@mkdir -p $(BIN)
	GOOS=js GOARCH=wasm $(GO) build -o $(BIN)/u64.wasm ./cmd/u64wasm
	@cp "$$($(GO) env GOROOT)/lib/wasm/wasm_exec.js" $(BIN)/ 2>/dev/null \
		|| cp "$$($(GO) env GOROOT)/misc/wasm/wasm_exec.js" $(BIN)/ 2>/dev/null \
		|| echo "note: wasm_exec.js not found under GOROOT; locate it for your Go version"
	@echo "built $(BIN)/u64.wasm (+ wasm_exec.js loader)"

install:
	$(GO) install .

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	$(GO) fmt ./...

tidy:
	$(GO) mod tidy

# Run as the MCP daemon. HOST is required (the Ultimate 64's IP/hostname).
run: build
	@if [ -z "$(HOST)" ]; then \
		echo "set HOST=<ultimate64-ip>, e.g. make run HOST=192.168.1.64"; exit 1; fi
	$(OUT) mcp -addr $(ADDR) -path $(PATH_) -host $(HOST)

# End-to-end transport check: start the MCP daemon (pointed at a dead
# device), exercise the handshake over HTTP, then shut it down. Verifies the
# protocol layer without needing real hardware.
smoke: build
	@$(OUT) mcp -addr :18099 -host 127.0.0.1:9 >/dev/null 2>&1 & \
	srv=$$!; sleep 0.6; \
	echo "initialize:"; \
	curl -s -X POST http://localhost:18099/mcp -H 'Content-Type: application/json' \
	  -d '{"jsonrpc":"2.0","id":1,"method":"initialize"}'; echo; \
	echo "tools/list:"; \
	curl -s -X POST http://localhost:18099/mcp -H 'Content-Type: application/json' \
	  -d '{"jsonrpc":"2.0","id":2,"method":"tools/list"}'; echo; \
	kill $$srv 2>/dev/null

clean:
	rm -rf $(BIN)
