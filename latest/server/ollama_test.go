// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const chat = "/ollama/v1/chat/completions"

var jsonType = []string{"Content-Type", "application/json", "Origin", "http://" + testHost, "Sec-Fetch-Site", "same-origin"}

func ollamaEnv(t *testing.T, f http.HandlerFunc) *env {
	t.Helper()
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	return newEnv(t, "RGIS_OLLAMA_URL", up.URL, "RGIS_OLLAMA_PING_MS", "20")
}

func TestOllamaPassesTheAssistantsCalls(t *testing.T) {
	e := ollamaEnv(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			t.Errorf("browser headers were passed on: %v", r.Header)
		}
		b, _ := io.ReadAll(r.Body)
		fmt.Fprintf(w, "%s %s %s", r.Method, r.URL.Path, b)
	})
	w := e.get("/ollama/v1/models", "Cookie", "a=b")
	wantStatus(t, w, 200)
	if got := w.Body.String(); got != "GET /v1/models " {
		t.Errorf("models: %q", got)
	}
	w = e.do("POST", chat, []byte(`{"model":"m"}`), jsonType...)
	wantStatus(t, w, 200)
	if got := w.Body.String(); got != `POST /v1/chat/completions {"model":"m"}` {
		t.Errorf("chat: %q", got)
	}
}

func TestOllamaRefusesTheRest(t *testing.T) {
	e := ollamaEnv(t, func(http.ResponseWriter, *http.Request) { t.Error("a refused request reached Ollama") })
	for _, p := range []string{"/ollama", "/ollama/api/pull", "/ollama/api/delete", "/ollama/v1/models/x", "/ollama/v1/../api/tags", "/ollama/v1/embeddings"} {
		wantErr(t, e.do("POST", p, []byte("{}"), jsonType...), 404, "not_found")
	}
	wantErr(t, e.get(chat), 405, "method_not_allowed")
	wantErr(t, e.do("POST", chat, []byte("{}"), "Content-Type", "text/plain"), 415, "bad_content_type")
	wantErr(t, e.do("POST", chat, []byte("{}"), "Content-Type", "application/json", "Origin", "https://other.cyverse.run"), 403, "forbidden_origin")
	wantErr(t, e.get("/ollama/v1/models", "Sec-Fetch-Site", "same-site"), 403, "forbidden_origin")
}

func TestOllamaIsAbsentWithoutAnAddress(t *testing.T) {
	wantErr(t, newEnv(t).get("/ollama/v1/models"), 404, "not_found")
}

func TestOllamaDown(t *testing.T) {
	e := newEnv(t, "RGIS_OLLAMA_URL", "http://127.0.0.1:1")
	wantErr(t, e.do("POST", chat, []byte(`{"stream":true}`), jsonType...), 503, "model_unavailable")
}

func TestOllamaPingIsBounded(t *testing.T) {
	for _, v := range []string{"0", "86400001", "9223372036854775807"} {
		if _, err := loadConfig(lookupMap(map[string]string{"RGIS_OLLAMA_PING_MS": v})); err == nil {
			t.Errorf("%s was accepted", v)
		}
	}
}

func TestOllamaAddressIsChecked(t *testing.T) {
	for _, u := range []string{"127.0.0.1:11434", "file:///x", "http://"} {
		if _, err := loadConfig(lookupMap(map[string]string{"RGIS_OLLAMA_URL": u})); err == nil {
			t.Errorf("%q was accepted", u)
		}
	}
}

func TestOllamaStreamStaysAliveWhileTheModelIsSilent(t *testing.T) {
	e := ollamaEnv(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(90 * time.Millisecond)
		_, _ = io.WriteString(w, "data: {\"a\":")
		_ = http.NewResponseController(w).Flush()
		time.Sleep(90 * time.Millisecond) // inside an event: nothing may be put here
		_, _ = io.WriteString(w, "1}\n\ndata: [DONE]\n\n")
	})
	w := e.do("POST", chat, []byte(`{"stream":true}`), jsonType...)
	wantStatus(t, w, 200)
	got := w.Body.String()
	if !strings.HasPrefix(got, ": waiting for the model\n\n") || !strings.HasSuffix(got, "\n\ndata: {\"a\":1}\n\ndata: [DONE]\n\n") {
		t.Errorf("stream: %q", got)
	}
	if ct := w.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type %q", ct)
	}
}

func TestOllamaErrors(t *testing.T) {
	refuse := func(wait time.Duration) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(wait)
			w.WriteHeader(400)
			_, _ = io.WriteString(w, "{\"error\":{\"message\":\"too long\"}}\n")
		}
	}
	w := ollamaEnv(t, refuse(0)).do("POST", chat, []byte(`{"stream":true}`), jsonType...)
	wantStatus(t, w, 400)
	w = ollamaEnv(t, refuse(90*time.Millisecond)).do("POST", chat, []byte(`{"stream":true}`), jsonType...)
	if !strings.HasSuffix(w.Body.String(), "data: {\"error\":{\"message\":\"too long\"}}\n\n") {
		t.Errorf("late error: %q", w.Body.String())
	}
}

func TestOllamaReplyCutShort(t *testing.T) {
	e := ollamaEnv(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "data: {\"a\":")
		_ = http.NewResponseController(w).Flush()
		panic(http.ErrAbortHandler) // the connection drops inside an event
	})
	got := e.do("POST", chat, []byte(`{"stream":true}`), jsonType...).Body.String()
	if got != "data: {\"a\":\n\ndata: {\"error\":{\"message\":\"The AI model stopped answering.\"}}\n\n" {
		t.Errorf("cut stream: %q", got)
	}
}

func TestOllamaPlainReplyStaysAliveWhileTheModelIsSilent(t *testing.T) {
	slow := func(status int, body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			time.Sleep(90 * time.Millisecond)
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
		}
	}
	for _, c := range [][2]string{{"200", `{"choices":[]}`}, {"400", `{"error":{"message":"too long"}}`}} {
		status := 200
		if c[0] == "400" {
			status = 400
		}
		w := ollamaEnv(t, slow(status, c[1])).do("POST", chat, []byte(`{"stream":false}`), jsonType...)
		wantStatus(t, w, 200) // sent with the first space
		got := w.Body.String()
		if !strings.HasPrefix(got, " ") || strings.TrimLeft(got, " ") != c[1] {
			t.Errorf("plain reply: %q", got)
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/json" {
			t.Errorf("Content-Type %q", ct)
		}
	}
	// A quick answer keeps Ollama's own status.
	w := ollamaEnv(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(400) }).do("POST", chat, []byte(`{}`), jsonType...)
	wantStatus(t, w, 400)
}

func TestOllamaReasoning(t *testing.T) {
	for _, c := range [][3]string{
		{`{"model":"m","n":1.50}`, "none", `{"model":"m","n":1.50,"reasoning_effort":"none"}`},
		{`{"reasoning_effort":"high"}`, "none", `{"reasoning_effort":"high"}`},
		{`{"model":"m"}`, "", `{"model":"m"}`},
		{`not json`, "none", `not json`},
		{`null`, "none", `null`},
	} {
		var m map[string]json.RawMessage
		_ = json.Unmarshal([]byte(c[0]), &m)
		if got := string(withReasoning([]byte(c[0]), m, c[1])); got != c[2] {
			t.Errorf("%s with %q: %s", c[0], c[1], got)
		}
	}
}
