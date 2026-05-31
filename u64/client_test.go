package u64

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestWriteMemPutShape verifies WriteMem uses the body-less PUT form, passing
// bytes as a hex 'data' query arg and chunking at 128 bytes.
func TestWriteMemPutShape(t *testing.T) {
	type call struct {
		method, addr, data string
		hasBody            bool
	}
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := make([]byte, 1)
		n, _ := r.Body.Read(body)
		calls = append(calls, call{
			method:  r.Method,
			addr:    r.URL.Query().Get("address"),
			data:    r.URL.Query().Get("data"),
			hasBody: n > 0,
		})
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	c := New(strings.TrimPrefix(srv.URL, "http://"), "")
	data := make([]byte, 300) // > 128: must split into 3 chunks (128+128+44)
	for i := range data {
		data[i] = byte(i)
	}
	n, err := c.WriteMem(0xC000, data)
	if err != nil {
		t.Fatalf("WriteMem: %v", err)
	}
	if n != len(data) {
		t.Errorf("wrote %d, want %d", n, len(data))
	}
	if len(calls) != 3 {
		t.Fatalf("made %d calls, want 3 (128-byte chunks)", len(calls))
	}
	for i, c := range calls {
		if c.method != http.MethodPut {
			t.Errorf("call %d method = %s, want PUT", i, c.method)
		}
		if c.hasBody {
			t.Errorf("call %d has a request body; PUT form should be body-less", i)
		}
		if c.data == "" {
			t.Errorf("call %d missing hex data query", i)
		}
	}
	if calls[0].addr != "0xc000" || calls[1].addr != "0xc080" || calls[2].addr != "0xc100" {
		t.Errorf("chunk addresses = %q/%q/%q, want 0xc000/0xc080/0xc100", calls[0].addr, calls[1].addr, calls[2].addr)
	}
}
