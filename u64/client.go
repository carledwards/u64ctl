// Package u64 is a thin client for the Ultimate 64
// REST API (the "/v1" routes documented at
// https://1541u-documentation.readthedocs.io/en/latest/api/api_calls.html).
//
// It deliberately does not model the full surface — only the calls the MCP
// server exposes today: device info, memory reads, and machine control.
// Routes use the Ultimate's "<route>:<command>" convention, e.g.
// GET /v1/machine:readmem?address=0x1000&length=256.
package u64

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Client talks to one Ultimate device over HTTP.
//
// All requests are serialized through mu: the Ultimate's minimal HTTP server
// does not tolerate concurrent requests (overlapping calls — especially a
// POST body racing the rapid readmem polling — wedge it, after which
// POST/attachment endpoints fail). One request fully completes before the
// next begins. A single Client shared by all callers therefore guarantees
// at most one in-flight device request.
type Client struct {
	BaseURL  string // e.g. "http://192.168.1.64"
	Password string // optional; sent as X-Password (firmware 3.12+)
	HTTP     *http.Client
	// Trace, if set, is called once per request with the method, full URL,
	// response status (0 on transport error), and any error. It never sees
	// the password (sent as a header, not in the URL).
	Trace func(method, url string, status int, err error)

	mu sync.Mutex // serializes device access — one request in flight at a time
}

// New builds a client for the given host (IP or hostname, no scheme).
func New(host, password string) *Client {
	host = strings.TrimSuffix(strings.TrimPrefix(host, "http://"), "/")
	return NewURL("http://"+host, password)
}

// NewURL builds a client against a fully-formed base URL, used verbatim (the
// device's "/v1/..." paths are appended to it). Use this when the API isn't
// reached directly at http://<host> — e.g. a WASM build that calls a
// same-origin proxy path like "https://app.example/u64" which a server
// reverse-proxies to the device, avoiding browser CORS.
func NewURL(baseURL, password string) *Client {
	return &Client{
		BaseURL:  strings.TrimSuffix(baseURL, "/"),
		Password: password,
		// DisableCompression: Go otherwise sends "Accept-Encoding: gzip" and
		// the Ultimate gzips the response on its slow CPU (seconds of delay).
		// (No effect on the js/wasm build, which uses fetch.)
		HTTP: &http.Client{
			Timeout:   10 * time.Second,
			Transport: &http.Transport{DisableCompression: true},
		},
	}
}

// do issues a request and returns the body, failing on non-2xx status.
func (c *Client) do(method, path string, q url.Values) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u := c.BaseURL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(method, u, nil)
	if err != nil {
		return nil, err
	}
	if c.Password != "" {
		req.Header.Set("X-Password", c.Password)
	}
	resp, err := c.HTTP.Do(req)
	c.trace(method, u, resp, err)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// trace invokes the Trace hook (if any) for one completed request.
func (c *Client) trace(method, url string, resp *http.Response, err error) {
	if c.Trace == nil {
		return
	}
	status := 0
	if resp != nil {
		status = resp.StatusCode
	}
	c.Trace(method, url, status, err)
}

// Info returns the raw JSON from GET /v1/info (product, firmware/FPGA/core
// versions, hostname, unique ID).
func (c *Client) Info() (string, error) {
	b, err := c.do(http.MethodGet, "/v1/info", nil)
	return string(b), err
}

// Version returns the raw JSON from GET /v1/version (the API version).
func (c *Client) Version() (string, error) {
	b, err := c.do(http.MethodGet, "/v1/version", nil)
	return string(b), err
}

// ReadMem reads length bytes starting at addr via GET /v1/machine:readmem.
// The response body is the raw binary memory contents.
func (c *Client) ReadMem(addr uint16, length int) ([]byte, error) {
	q := url.Values{}
	q.Set("address", fmt.Sprintf("0x%04x", addr))
	q.Set("length", fmt.Sprintf("%d", length))
	return c.do(http.MethodGet, "/v1/machine:readmem", q)
}

// maxWriteChunk is the device's per-call limit for the PUT writemem form
// (hex in the 'data' query arg is capped at 128 bytes). Longer writes split
// across calls.
const maxWriteChunk = 128

// WriteMem writes data starting at addr via PUT /v1/machine:writemem, passing
// the bytes as a hex 'data' query argument (no request body), splitting into
// <=128-byte chunks. This is the form the device's own web UI uses for small
// writes, and unlike the POST-body form it works reliably (the Ultimate's
// minimal server rejects POST attachments with "could not read data from
// attachment", and a body-less PUT also sails through a reverse proxy). It
// returns the number of bytes written before any error.
func (c *Client) WriteMem(addr uint16, data []byte) (int, error) {
	written := 0
	for off := 0; off < len(data); off += maxWriteChunk {
		end := min(off+maxWriteChunk, len(data))
		chunk := data[off:end]
		q := url.Values{}
		q.Set("address", fmt.Sprintf("0x%04x", addr+uint16(off)))
		q.Set("data", hex.EncodeToString(chunk))
		if _, err := c.do(http.MethodPut, "/v1/machine:writemem", q); err != nil {
			return written, err
		}
		written += len(chunk)
	}
	return written, nil
}

// MachineCommand issues a parameterless PUT /v1/machine:<cmd>, e.g.
// "reset", "reboot", "pause", "resume". Returns the JSON response body.
func (c *Client) MachineCommand(cmd string) (string, error) {
	b, err := c.do(http.MethodPut, "/v1/machine:"+cmd, nil)
	return string(b), err
}

// doBody issues a request carrying a raw body (e.g. a PRG upload) and
// returns the response body, failing on non-2xx status.
func (c *Client) doBody(method, path, contentType string, body []byte) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	u := c.BaseURL + path
	req, err := http.NewRequest(method, u, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if c.Password != "" {
		req.Header.Set("X-Password", c.Password)
	}
	resp, err := c.HTTP.Do(req)
	c.trace(method, u, resp, err)
	if err != nil {
		return nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	rb, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(rb)))
	}
	return rb, nil
}

// RunPRG uploads a .prg image (2-byte load-address header + bytes) and runs
// it via POST /v1/runners:run_prg.
func (c *Client) RunPRG(prg []byte) (string, error) {
	b, err := c.doBody(http.MethodPost, "/v1/runners:run_prg", "application/octet-stream", prg)
	return string(b), err
}

// LoadPRG uploads a .prg image into memory without running it, via
// POST /v1/runners:load_prg.
func (c *Client) LoadPRG(prg []byte) (string, error) {
	b, err := c.doBody(http.MethodPost, "/v1/runners:load_prg", "application/octet-stream", prg)
	return string(b), err
}

// RunCRT uploads a .crt cartridge image and starts the machine with it
// active, via POST /v1/runners:run_crt.
func (c *Client) RunCRT(crt []byte) (string, error) {
	b, err := c.doBody(http.MethodPost, "/v1/runners:run_crt", "application/octet-stream", crt)
	return string(b), err
}
