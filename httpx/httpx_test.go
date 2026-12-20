package httpx

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"uuid"

	protocol "github.com/radix54/anon-fb-protocol"
)

// decode runs DecodeJSON on body with the given limit.
func decode(body string, limit int64, v any) error {
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	return DecodeJSON(httptest.NewRecorder(), r, limit, v)
}

func TestDecodeJSON(t *testing.T) {
	var got protocol.SubmitRequest
	if err := decode(`{"c":"AQI=","sigma":"AwQ="}`+"\n", 1024, &got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Envelope, []byte{1, 2}) || !bytes.Equal(got.Signature, []byte{3, 4}) {
		t.Fatalf("got %+v", got)
	}
}

func TestDecodeJSONRejects(t *testing.T) {
	cases := map[string]string{
		"empty":            ``,
		"not JSON":         `c=AQI=`,
		"unknown member":   `{"c":"AQI=","sigma":"AwQ=","x":1}`,
		"repeated member":  `{"c":"AQI=","c":"AQI=","sigma":"AwQ="}`,
		"escaped repeat":   `{"c":"AQI=","\u0063":"AQI=","sigma":"AwQ="}`,
		"other case":       `{"C":"AQI=","sigma":"AwQ="}`,
		"trailing value":   `{"c":"AQI=","sigma":"AwQ="} {}`,
		"unpadded base64":  `{"c":"AQI","sigma":"AwQ="}`,
		"base64 with gaps": `{"c":"AQ I=","sigma":"AwQ="}`,
		"invalid UTF-8":    "{\"c\":\"AQI=\",\"sigma\":\"\xff\"}",
		"array":            `[]`,
	}
	for name, body := range cases {
		var v protocol.SubmitRequest
		if err := decode(body, 1024, &v); !errors.Is(err, ErrBadJSON) {
			t.Errorf("%s: err = %v, want ErrBadJSON", name, err)
		}
	}
}

func TestDecodeJSONLimit(t *testing.T) {
	body := `{"c":"AQI=","sigma":"AwQ="}`
	var v protocol.SubmitRequest
	if err := decode(body, int64(len(body)), &v); err != nil {
		t.Fatalf("body at the limit: %v", err)
	}
	if err := decode(body, int64(len(body))-1, &v); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("body over the limit: err = %v, want ErrTooLarge", err)
	}
}

func TestWriteDecodeError(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
	}{
		{ErrTooLarge, http.StatusRequestEntityTooLarge, protocol.CodeInvalidSize},
		{ErrBadJSON, http.StatusBadRequest, protocol.CodeBadRequest},
	}
	for _, c := range cases {
		rec := httptest.NewRecorder()
		WriteDecodeError(rec, c.err)
		var body protocol.APIError
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != c.status || body.Code != c.code {
			t.Errorf("%v: %d %q, want %d %q", c.err, rec.Code, body.Code, c.status, c.code)
		}
	}
}

func TestWriteJSON(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteJSON(rec, http.StatusCreated, protocol.RoundResult{Threshold: 3})
	h := rec.Header()
	if rec.Code != http.StatusCreated || h.Get("Content-Type") != "application/json" ||
		h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("status %d, headers %v", rec.Code, h)
	}
	// Nil slices are written as empty arrays and empty strings, never null,
	// so clients need no special case.
	body := rec.Body.String()
	for _, want := range []string{`"t":3`, `"items":[]`, `"ring":[]`, `"pk_e":""`} {
		if !strings.Contains(body, want) {
			t.Errorf("body %s lacks %s", body, want)
		}
	}
}

func TestWriteError(t *testing.T) {
	rec := httptest.NewRecorder()
	WriteError(rec, http.StatusConflict, protocol.CodeDuplicate, "already staged")
	want := `{"code":"duplicate","message":"already staged"}`
	if rec.Code != http.StatusConflict || rec.Body.String() != want {
		t.Fatalf("%d %s, want 409 %s", rec.Code, rec.Body.String(), want)
	}
}

func TestInternalError(t *testing.T) {
	rec := httptest.NewRecorder()
	InternalError(rec)
	if rec.Code != http.StatusInternalServerError || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
}

func TestParseUUID(t *testing.T) {
	want := uuid.MustParse("6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f")
	if got, ok := ParseUUID("6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f"); !ok || got != want {
		t.Fatalf("ParseUUID = %v, %v", got, ok)
	}
	for _, s := range []string{
		"",
		"6F1C2D3E-4B5A-4C6D-9E8F-0A1B2C3D4E5F",
		"{6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f}",
		"urn:uuid:6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f",
		"6f1c2d3e4b5a4c6d9e8f0a1b2c3d4e5f",
		"6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5",
		"6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5g",
	} {
		if _, ok := ParseUUID(s); ok {
			t.Errorf("ParseUUID(%q) accepted", s)
		}
	}
}

func TestNewServerBoundsClients(t *testing.T) {
	srv := newServer(http.NotFoundHandler(), nil)
	if srv.ReadHeaderTimeout == 0 || srv.ReadTimeout == 0 || srv.WriteTimeout == 0 ||
		srv.IdleTimeout == 0 || srv.MaxHeaderBytes != 16<<10 || srv.ErrorLog == nil {
		t.Fatalf("server not bounded: %+v", srv)
	}
}

func TestServeShutsDownWithContext(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) })
	go func() { done <- Serve(ctx, ln, h, nil) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusTeapot {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the context was cancelled")
	}
}

func TestServeReturnsListenerError(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_ = ln.Close()
	if err := Serve(context.Background(), ln, http.NotFoundHandler(), nil); err == nil {
		t.Fatal("Serve on a closed listener returned nil")
	}
}

// FuzzDecodeJSON checks that DecodeJSON never panics, fails only with its two
// errors, and that whatever it accepts survives a write and a second read.
func FuzzDecodeJSON(f *testing.F) {
	f.Add(`{"opens_at":"2026-12-21T09:00:00Z","closes_at":"2026-12-22T09:00:00Z","pk_e":"AQI="}`)
	f.Add(`{"opens_at":"2026-12-21T09:00:00+01:00","closes_at":null,"pk_e":""}`)
	f.Add(`{"pk_e":"AQI=","pk_e":"AQI="}`)
	f.Fuzz(func(t *testing.T, body string) {
		var v protocol.CreateRoundRequest
		err := decode(body, 1<<10, &v)
		if err != nil {
			if !errors.Is(err, ErrBadJSON) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		again, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var w protocol.CreateRoundRequest
		if err := decode(string(again), 1<<20, &w); err != nil {
			t.Fatalf("re-encoded %s is refused: %v", again, err)
		}
		if !w.OpensAt.Equal(v.OpensAt) || !w.ClosesAt.Equal(v.ClosesAt) || !bytes.Equal(w.EvaluatorKey, v.EvaluatorKey) {
			t.Fatalf("round trip changed %+v into %+v", v, w)
		}
	})
}

// FuzzParseUUID checks that ParseUUID accepts a string only in the form
// uuid.UUID.String gives it back.
func FuzzParseUUID(f *testing.F) {
	f.Add("6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f")
	f.Add("6F1C2D3E-4B5A-4C6D-9E8F-0A1B2C3D4E5F")
	f.Add("{6f1c2d3e-4b5a-4c6d-9e8f-0a1b2c3d4e5f}")
	f.Fuzz(func(t *testing.T, s string) {
		u, ok := ParseUUID(s)
		if !ok {
			return
		}
		if u.String() != s || len(s) != 36 {
			t.Fatalf("ParseUUID accepted %q as %v", s, u)
		}
	})
}
