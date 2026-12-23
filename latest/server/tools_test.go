// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func toolServer(t *testing.T) (*env, *server) {
	t.Helper()
	e := newEnv(t, "RGIS_OLLAMA_URL", "http://127.0.0.1:1")
	c, err := loadConfig(lookupMap(e.vars))
	if err != nil {
		t.Fatal(err)
	}
	return e, newServer(c)
}

func useTool(t *testing.T, s *server, name string, args map[string]any) string {
	t.Helper()
	r, _ := http.NewRequest("POST", "http://"+testHost+chat, nil)
	for i := range s.tools {
		if s.tools[i].name == name {
			s.tools[i].note(args)
			b, err := json.Marshal(s.tools[i].run(context.Background(), r, args))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatalf("no tool %s", name)
	return ""
}

func wantIn(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s\n  lacks %s", got, w)
		}
	}
}

func TestToolSchemasAreJSON(t *testing.T) {
	_, s := toolServer(t)
	for _, tool := range s.tools {
		if !json.Valid([]byte(tool.params)) {
			t.Errorf("%s: params are not JSON", tool.name)
		}
	}
}

func TestToolList(t *testing.T) {
	_, s := toolServer(t)
	for _, p := range []string{"", "/", "/iplant/home", "/iplant/home/"} {
		wantIn(t, useTool(t, s, "datastore_list", map[string]any{"path": p}), `"/iplant/home/alice"`, `"/iplant/home/shared"`)
	}
	wantIn(t, useTool(t, s, "datastore_list", map[string]any{"path": home + "/"}), `"total":3`, `"dem.tif"`, `"sub","type":"dir"`)
	wantIn(t, useTool(t, s, "datastore_list", map[string]any{"path": home, "offset": 2.0}), `"entries":[{"name":"notes.txt"`)
	for _, o := range []any{-5.0, 1e300, "x"} {
		useTool(t, s, "datastore_list", map[string]any{"path": home, "offset": o})
	}
}

func TestToolFind(t *testing.T) {
	_, s := toolServer(t)
	wantIn(t, useTool(t, s, "datastore_find", map[string]any{"name": "INNER csv"}), home+"/sub/inner.csv", `"complete":true`)
	wantIn(t, useTool(t, s, "datastore_find", map[string]any{"name": "*.tif"}), home+"/dem.tif")
	wantIn(t, useTool(t, s, "datastore_find", map[string]any{"name": "zzz"}), `"found":[]`)
	wantIn(t, useTool(t, s, "datastore_find", map[string]any{}), "name is required")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b, _ := json.Marshal(s.toolFind(ctx, map[string]any{"name": "dem"}))
	wantIn(t, string(b), `"complete":false`)
}

func TestToolInfo(t *testing.T) {
	e, s := toolServer(t)
	e.write(e.ds+home+"/my webgl é.csv", []byte("lon,lat\n1,2\n"))
	wantIn(t, useTool(t, s, "datastore_info", map[string]any{"path": home + "/my webgl é.csv"}),
		`"text":"lon,lat\n1,2\n"`, `"url":"http://`+testHost+`/fs/iplant/home/alice/my%20%77ebgl%20%C3%A9.csv"`, `"command":"layer.addUrl"`)
	e.write(e.ds+home+"/long.txt", []byte(strings.Repeat("é", 4000)))
	wantIn(t, useTool(t, s, "datastore_info", map[string]any{"path": home + "/long.txt"}), `"next_offset":3000`)
	e.write(e.ds+home+"/bin.tif", []byte{'I', 'I', 0, 1})
	if got := useTool(t, s, "datastore_info", map[string]any{"path": home + "/bin.tif"}); strings.Contains(got, `"text"`) {
		t.Errorf("binary content was shown: %s", got)
	}
	wantIn(t, useTool(t, s, "datastore_info", map[string]any{"path": home + "/sub"}), "use datastore_list")
}

func TestToolsStayInTheDataStore(t *testing.T) {
	e, s := toolServer(t)
	if err := os.Symlink(e.outside, e.ds+home+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(e.outside+"/secret.txt", e.ds+home+"/s.txt"); err != nil {
		t.Fatal(err)
	}
	e.write(e.ds+home+"/.hidden", []byte("secret"))
	for _, p := range []string{"/etc/passwd", "/iplant/home/bob/private.txt", home + "/../bob/private.txt", home + "/link/secret.txt",
		home + "/s.txt", home + "/.hidden", e.outside + "/secret.txt", "relative", home + "//dem.tif"} {
		got := useTool(t, s, "datastore_info", map[string]any{"path": p})
		wantIn(t, got, `"error"`)
		if strings.Contains(got, `"text"`) {
			t.Errorf("%s was read: %s", p, got)
		}
	}
	for _, p := range []string{"/etc", "/iplant/home/bob", home + "/..", home + "/link"} {
		wantIn(t, useTool(t, s, "datastore_list", map[string]any{"path": p}), `"error"`)
		wantIn(t, useTool(t, s, "datastore_find", map[string]any{"path": p, "name": "txt"}), `"error"`)
	}
	if got := useTool(t, s, "datastore_find", map[string]any{"name": "secret"}); strings.Contains(got, "secret.txt") {
		t.Errorf("find followed a link: %s", got)
	}
	if got := useTool(t, s, "datastore_list", map[string]any{"path": home}); strings.Contains(got, "hidden") || strings.Contains(got, "link") {
		t.Errorf("list: %s", got)
	}
}

// ---- the loop

const assistantChat = `{"model":"m","stream":true,"temperature":0.5,"tools":[{"type":"function","function":{"name":"run_command"}}],"messages":[{"role":"system","content":"S"},{"role":"user","content":"U"}]}`

func event(delta, finish string) string {
	return fmt.Sprintf("data: {\"choices\":[{\"index\":0,\"delta\":%s,\"finish_reason\":%s}]}\n\n", delta, finish)
}

func callEvent(name, args string) string {
	a, _ := json.Marshal(args)
	return event(`{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"`+name+`","arguments":`+string(a)+`}}]}`, "null")
}

// script answers each request with the next reply, repeating the last one.
type script struct {
	mu   sync.Mutex
	got  []string
	says []string
}

func (c *script) serve(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.got = append(c.got, string(b))
	say := c.says[min(len(c.got), len(c.says))-1]
	c.mu.Unlock()
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, say)
}

const done = "data: [DONE]\n\n"

func TestAssistantUsesAHostTool(t *testing.T) {
	c := &script{says: []string{
		event(`{"content":"Looking. "}`, "null") + callEvent("datastore_list", `{"path":"`+home+`"}`) + event("{}", `"tool_calls"`) + done,
		event(`{"content":"Found dem.tif"}`, "null") + event("{}", `"stop"`) + done,
	}}
	e := ollamaEnv(t, c.serve)
	w := e.do("POST", chat, []byte(assistantChat), jsonType...)
	wantStatus(t, w, 200)
	got := w.Body.String()
	wantIn(t, got, "Looking. ", "*› Listed "+home+"*", "Found dem.tif", `"stop"`)
	if strings.Contains(got, "tool_calls") || strings.Count(got, "[DONE]") != 1 {
		t.Errorf("the page saw the host's tool: %s", got)
	}
	if len(c.got) != 2 {
		t.Fatalf("%d requests", len(c.got))
	}
	wantIn(t, c.got[0], `"datastore_find"`, `"run_command"`, "CyVerse Data Store", `- Home: /iplant/home/alice`, `"temperature":0.5`)
	wantIn(t, c.got[1], `"role":"tool"`, `"tool_call_id":"c1"`, "dem.tif", `"Looking. "`)
}

func TestHistoryIsTidied(t *testing.T) {
	c := &script{says: []string{event(`{"content":"ok"}`, `"stop"`) + done}}
	history := `{"role":"assistant","content":"Hm. *› Listed /a*\n\n*› Looked at /b*\n\nkept *text*","tool_calls":[{"id":"q"}]},` +
		`{"role":"tool","tool_call_id":"q","content":"{\"pending\":true,\"url\":\"http://x/a\"}"},{"role":"tool","content":"{\"pending\":false}"}`
	body := strings.Replace(assistantChat, `{"role":"user","content":"U"}`, `{"role":"user","content":"*› mine*"},`+history, 1)
	ollamaEnv(t, c.serve).do("POST", chat, []byte(body), jsonType...)
	wantIn(t, c.got[0], `"Hm. kept *text*"`, `"tool_calls":[{"id":"q"}]`, "Do not add it again", "*› mine*", `{\"pending\":false}`)
}

func TestAssistantKeepsRustGISsCalls(t *testing.T) {
	c := &script{says: []string{callEvent("run_command", `{"command":"x"}`) + event("{}", `"tool_calls"`) + done}}
	got := ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...).Body.String()
	if want := c.says[0]; got != want {
		t.Errorf("got %q\nwant %q", got, want)
	}
}

func TestAssistantMixedCalls(t *testing.T) {
	mixed := `{"tool_calls":[{"index":0,"id":"a","function":{"name":"run_command","arguments":"{}"}},{"index":1,"id":"b","function":{"name":"datastore_list","arguments":"{}"}}]}`
	c := &script{says: []string{event(mixed, `"tool_calls"`) + done, event(`{"content":"ok"}`, `"stop"`) + done}}
	got := ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...).Body.String()
	if strings.Contains(got, "run_command") || len(c.got) != 2 || strings.Contains(c.got[1], `"id":"a"`) {
		t.Errorf("reply %s\nrequests %v", got, c.got)
	}
}

func TestAssistantToolRoundsEnd(t *testing.T) {
	c := &script{says: []string{callEvent("datastore_list", `not json`) + event("{}", `"tool_calls"`) + done}}
	got := ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...).Body.String()
	if len(c.got) != toolRounds+1 || !strings.Contains(got, "[DONE]") {
		t.Errorf("%d requests, reply %s", len(c.got), got)
	}
	last := c.got[len(c.got)-1]
	if strings.Contains(last, `"datastore_find"`) || !strings.Contains(last, `"run_command"`) {
		t.Error("the last request should offer RustGIS's tools only")
	}
	wantIn(t, c.got[1], "not a JSON object")
}

func TestRequestsWithoutRustGISsToolsAreLeftAlone(t *testing.T) {
	for _, body := range []string{
		`{"model":"m","stream":true,"messages":[]}`,
		`{"model":"m","stream":true,"tools":[{"type":"function","function":{"name":"other"}}],"messages":[]}`,
	} {
		c := &script{says: []string{event(`{"content":"x"}`, `"stop"`) + done}}
		ollamaEnv(t, c.serve).do("POST", chat, []byte(body), jsonType...)
		if c.got[0] != body {
			t.Errorf("sent %s", c.got[0])
		}
	}
}

func TestAssistantToolLoopErrors(t *testing.T) {
	c := &script{says: []string{event(`{"content":"half"}`, "null")}}
	got := ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...).Body.String()
	wantIn(t, got, "half", "stopped answering")

	w := ollamaEnv(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(400)
		_, _ = io.WriteString(w, `{"error":{"message":"too long"}}`)
	}).do("POST", chat, []byte(assistantChat), jsonType...)
	wantStatus(t, w, 400)
	wantIn(t, w.Body.String(), "too long")
	wantErr(t, newEnv(t, "RGIS_OLLAMA_URL", "http://127.0.0.1:1").do("POST", chat, []byte(assistantChat), jsonType...), 503, "model_unavailable")
}

func TestToolResultsAreCutAndSlowToolsAreLeft(t *testing.T) {
	_, s := toolServer(t)
	s.cfg.ollamaPing, s.cfg.toolTimeout = 5*time.Millisecond, 20*time.Millisecond
	var b strings.Builder
	out := &eventStream{w: recorder{&b}, rc: http.NewResponseController(recorder{&b})}
	tool := &hostTool{name: "x", run: func(ctx context.Context, _ *http.Request, _ map[string]any) any { <-ctx.Done(); return "late" }}
	if got := s.runTool(context.Background(), nil, tool, nil, out); got != "late" {
		t.Errorf("got %v", got)
	}
	wantIn(t, b.String(), ": waiting")
	tool.run = func(context.Context, *http.Request, map[string]any) any { panic("no") }
	j, _ := json.Marshal(s.runTool(context.Background(), nil, tool, nil, out))
	wantIn(t, string(j), "the tool failed")
}

type recorder struct{ b *strings.Builder }

func (r recorder) Header() http.Header         { return http.Header{} }
func (r recorder) Write(p []byte) (int, error) { return r.b.Write(p) }
func (r recorder) WriteHeader(int)             {}
