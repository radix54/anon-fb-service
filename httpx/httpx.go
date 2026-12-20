// Package httpx holds the HTTP plumbing the services share: strict JSON request
// bodies with a size limit, JSON responses, errors with protocol codes, strict
// UUID path values, and a server with timeouts and a graceful shutdown.
package httpx

import (
	"context"
	"encoding/json/v2"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"time"
	"uuid"

	protocol "github.com/radix54/anon-fb-protocol"
)

var (
	// ErrTooLarge means a request body is over the endpoint's limit.
	ErrTooLarge = errors.New("httpx: request body too large")
	// ErrBadJSON means a request body is not exactly one JSON value of the
	// expected shape.
	ErrBadJSON = errors.New("httpx: malformed JSON body")
)

// DecodeJSON reads r's body, at most limit bytes, and decodes it into v.
// Decoding is strict (encoding/json/v2): member names must match exactly,
// unknown and repeated members are refused, and so are trailing data, invalid
// UTF-8 and loose base64. It returns ErrTooLarge or ErrBadJSON. A missing
// member or a null leaves its field at the zero value, so callers still check
// every field, sizes included.
func DecodeJSON(w http.ResponseWriter, r *http.Request, limit int64, v any) error {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
	if err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return ErrTooLarge
		}
		return ErrBadJSON
	}
	if err := json.Unmarshal(body, v, json.RejectUnknownMembers(true)); err != nil {
		return ErrBadJSON
	}
	return nil
}

// WriteDecodeError answers a DecodeJSON error: 413 invalid_size for a body
// over the limit, 400 bad_request otherwise.
func WriteDecodeError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrTooLarge) {
		WriteError(w, http.StatusRequestEntityTooLarge, protocol.CodeInvalidSize, "request body too large")
		return
	}
	WriteError(w, http.StatusBadRequest, protocol.CodeBadRequest, "malformed JSON body")
}

// WriteJSON writes v as a JSON body with the given status. Responses are never
// stored by a cache, since some carry keys (GET /me/key).
func WriteJSON(w http.ResponseWriter, status int, v any) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.MarshalWrite(w, v)
}

// WriteError writes a protocol.APIError body. message must never hold a
// secret or an identity.
func WriteError(w http.ResponseWriter, status int, code, message string) {
	WriteJSON(w, status, protocol.APIError{Code: code, Message: message})
}

// InternalError answers 500 with a plain text body that says nothing more.
// Callers decide whether to log: the submission service logs nothing per
// request, not even its failures.
func InternalError(w http.ResponseWriter) {
	http.Error(w, "internal error", http.StatusInternalServerError)
}

// ParseUUID accepts only the canonical form of a UUID: 36 characters, lower
// case hex digits and dashes, as uuid.UUID.String writes it. Every other
// spelling that uuid.Parse would also take is refused, so one id has one form.
func ParseUUID(s string) (uuid.UUID, bool) {
	u, err := uuid.Parse(s)
	if err != nil || u.String() != s {
		return uuid.UUID{}, false
	}
	return u, true
}

// Serve serves h on ln until ctx is done, then shuts the server down, giving
// requests in flight up to ten seconds. The server's own error log goes to
// errorLog, or nowhere if it is nil; net/http writes the client address into
// some of those lines.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, errorLog *log.Logger) error {
	srv := newServer(h, errorLog)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

// newServer returns the server Serve runs, with timeouts that bound slow
// clients and a 16 KiB limit on request headers.
func newServer(h http.Handler, errorLog *log.Logger) *http.Server {
	if errorLog == nil {
		errorLog = log.New(io.Discard, "", 0)
	}
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          errorLog,
	}
}
