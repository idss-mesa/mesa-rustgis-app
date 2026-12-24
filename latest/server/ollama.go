// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net/http"
	"time"
)

// maxChat bounds a chat request, which carries the conversation and its pictures.
const maxChat = 64 << 20

var errNoModel = &apiError{status: http.StatusServiceUnavailable, code: "model_unavailable",
	msg: "The AI model on this analysis is not answering yet. Try again in a minute."}

var errStopped = []byte(`{"error":{"message":"The AI model stopped answering."}}`)

// serveOllama passes RustGIS's AI Assistant on to the Ollama server inside the
// GPU image. Only the two calls the assistant makes exist here: Ollama has no
// login, and its other calls download, replace and delete models. Without
// RGIS_OLLAMA_URL (the CPU image) there is nothing here.
func (s *server) serveOllama(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", lockedCSP)
	h.Set("Cross-Origin-Resource-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	if e := s.guard(r, false); e != nil {
		writeError(w, r, e)
		return
	}
	want, ok := map[string]string{
		"/ollama/v1/models":           http.MethodGet,
		"/ollama/v1/chat/completions": http.MethodPost,
	}[r.URL.Path]
	if s.cfg.ollamaURL == "" || !ok {
		writeError(w, r, &apiError{status: http.StatusNotFound, code: "not_found", msg: "not found"})
		return
	}
	if r.Method != want {
		h.Set("Allow", want)
		writeError(w, r, &apiError{status: http.StatusMethodNotAllowed, code: "method_not_allowed", msg: "method not allowed"})
		return
	}
	var body []byte
	if want == http.MethodPost {
		// A form or text post needs no CORS preflight, so it is not taken.
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			writeError(w, r, &apiError{status: http.StatusUnsupportedMediaType, code: "bad_content_type", msg: "Content-Type must be application/json"})
			return
		}
		var err error
		if body, err = io.ReadAll(http.MaxBytesReader(w, r.Body, maxChat)); err != nil {
			writeError(w, r, &apiError{status: http.StatusRequestEntityTooLarge, code: "too_large", msg: "the request is too large or was cut short"})
			return
		}
	}

	// The request is read once: with its pictures it can be tens of megabytes.
	var chat map[string]json.RawMessage
	_ = json.Unmarshal(body, &chat)
	body = withReasoning(body, chat, s.cfg.ollamaReasoning)
	stream := string(chat["stream"]) == "true"

	// The browser going away ends the request, and with it the model's work.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	out := &eventStream{w: w, rc: http.NewResponseController(w), plain: !stream}
	if stream {
		if req, messages, ok := s.withTools(chat); ok {
			s.chatWithTools(ctx, r, out, req, messages)
			return
		}
	}
	resp, err := s.askOllama(ctx, want, r.URL.Path[len("/ollama"):], body, out)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("ollama: %v", err)
		}
		out.refuse(r, errNoModel)
		return
	}
	defer resp.Body.Close()
	if !stream || resp.StatusCode != http.StatusOK {
		out.pass(resp)
		return
	}

	chunks := make(chan []byte)
	var cut error // read once chunks is closed
	go func() {
		defer close(chunks)
		buf := make([]byte, 32<<10)
		for {
			n, err := resp.Body.Read(buf)
			if n > 0 {
				select {
				case chunks <- bytes.Clone(buf[:n]):
				case <-ctx.Done():
					return
				}
			}
			if err != nil {
				if err != io.EOF {
					cut = err
				}
				return
			}
		}
	}()
	out.start()
	tick := time.NewTicker(s.cfg.ollamaPing)
	defer tick.Stop()
	for {
		select {
		case c, ok := <-chunks:
			if !ok {
				// Ollama stopping in the middle of an answer must not look like the answer's end.
				if cut != nil && ctx.Err() == nil {
					log.Printf("ollama: reply cut short: %v", cut)
					out.fail(errStopped)
				}
				return
			}
			out.write(c)
			tick.Reset(s.cfg.ollamaPing)
		case <-tick.C:
			out.ping()
		}
	}
}

// askOllama sends one request and waits for the reply to begin. Meanwhile out
// is kept alive: reading a long conversation can take the model longer than
// the proxies in front of this server wait for a first byte.
func (s *server) askOllama(ctx context.Context, method, path string, body []byte, out *eventStream) (*http.Response, error) {
	// No browser header goes along: Ollama would refuse the page's Origin.
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.ollamaURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	type answer struct {
		resp *http.Response
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		resp, err := http.DefaultTransport.RoundTrip(req)
		answered <- answer{resp, err}
	}()
	tick := time.NewTicker(s.cfg.ollamaPing)
	defer tick.Stop()
	for {
		select {
		case a := <-answered:
			return a.resp, a.err
		case <-tick.C:
			out.ping()
		}
	}
}

// withReasoning asks for effort where the request names none. RustGIS sends
// none to Ollama and has no setting for it, and a small model left to itself
// can reason for minutes before a one-line answer. m is body, read; the effort
// is added to both.
func withReasoning(body []byte, m map[string]json.RawMessage, effort string) []byte {
	if effort == "" || m == nil {
		return body
	}
	if _, set := m["reasoning_effort"]; set {
		return body
	}
	m["reasoning_effort"], _ = json.Marshal(effort)
	out, err := json.Marshal(m)
	if err != nil {
		return body
	}
	return out
}

// eventStream writes server-sent events, with comment lines (which readers
// skip) while the model is silent. A plain reply is one JSON document instead,
// and what it gets while the model is silent is a space before the document.
type eventStream struct {
	w       http.ResponseWriter
	rc      *http.ResponseController
	plain   bool
	started bool
	tail    []byte
}

func (e *eventStream) start() {
	if e.started {
		return
	}
	e.started = true
	if e.plain {
		e.w.Header().Set("Content-Type", "application/json")
	} else {
		e.w.Header().Set("Content-Type", "text/event-stream")
	}
	e.w.Header().Set("X-Accel-Buffering", "no")
	e.w.WriteHeader(http.StatusOK)
	_ = e.rc.Flush()
}

func (e *eventStream) write(b []byte) {
	e.start()
	_, _ = e.w.Write(b)
	_ = e.rc.Flush()
	e.tail = append(e.tail, b...)
	e.tail = bytes.Clone(e.tail[max(0, len(e.tail)-2):])
}

// ping never splits an event.
func (e *eventStream) ping() {
	if e.plain {
		e.write([]byte(" "))
		return
	}
	if len(e.tail) == 0 || string(e.tail) == "\n\n" {
		e.write([]byte(": waiting for the model\n\n"))
	}
}

func (e *eventStream) fail(msg []byte) {
	if e.plain {
		e.write(msg)
		return
	}
	if len(e.tail) > 0 && string(e.tail) != "\n\n" {
		e.write([]byte("\n\n")) // the event that was cut
	}
	e.write([]byte("data: " + string(bytes.ReplaceAll(msg, []byte("\n"), []byte(" "))) + "\n\n"))
}

// say puts text of this server's own into the reply.
func (e *eventStream) say(text string) {
	b, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": map[string]string{"content": text}}}})
	e.write([]byte("data: " + string(b) + "\n\n"))
}

// refuse answers with an error, in the form the reply has taken so far.
func (e *eventStream) refuse(r *http.Request, err *apiError) {
	if e.started {
		e.fail(errStopped)
	} else {
		writeError(e.w, r, err)
	}
}

// pass hands on a reply that is not an event stream. After a ping the reply
// has begun, as 200: a plain body follows the spaces sent so far, and an error
// becomes an event.
func (e *eventStream) pass(resp *http.Response) {
	defer resp.Body.Close()
	if e.started && !e.plain {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		e.fail(bytes.TrimSpace(msg))
		return
	}
	if !e.started {
		e.w.Header().Set("Content-Type", "application/json")
		e.w.WriteHeader(resp.StatusCode)
	}
	_, _ = io.Copy(e.w, resp.Body)
}
