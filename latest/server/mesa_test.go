// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeMCP is a shell script that answers like mesa-mcp. Each start and each
// request goes to its log.
func fakeMCP(t *testing.T, answer string) (*mcpServer, func() string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := `#!/bin/sh
echo "start HOME=$HOME X=$IPLANT_USER" >> ` + log + `
echo "a log line"
while read -r line; do
  echo "$line" >> ` + log + `
  id=$(echo "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
    *'"initialize"'*) echo '{"jsonrpc":"2.0","method":"notifications/x"}'; echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{}}" ;;
    *tools/call*) ` + answer + ` ;;
  esac
done
`
	bin := filepath.Join(dir, "mcp")
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	m := &mcpServer{command: bin}
	t.Cleanup(func() { m.mu.Lock(); m.stop(); m.mu.Unlock() })
	return m, func() string { b, _ := os.ReadFile(log); return string(b) }
}

func mesaTool(m *mcpServer, ctx context.Context, name string, args map[string]any) string {
	for _, tool := range mesaTools(m) {
		if tool.name == name {
			tool.note(args)
			b, _ := json.Marshal(tool.run(ctx, nil, args))
			return string(b)
		}
	}
	return "no such tool"
}

func reply(structured string, isError string) string {
	return `echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"isError\":` + isError + `,\"structuredContent\":` + strings.ReplaceAll(structured, `"`, `\"`) + `}}"`
}

func TestMesaMetadataLeavesOutBookkeeping(t *testing.T) {
	t.Setenv("IPLANT_USER", "alice")
	m, log := fakeMCP(t, reply(`{"avus":[{"attribute":"ipc::project-owner","value":"bob","unit":"Bob B"},{"attribute":"ipc_UUID","value":"u"},{"attribute":"subject","value":"soil"}]}`, "false"))
	for range 2 {
		got := mesaTool(m, context.Background(), "mesa_metadata", map[string]any{"path": "/iplant/home/shared/x/"})
		wantIn(t, got, `"subject","value":"soil"`)
		if strings.Contains(strings.ToLower(got), "bob") || strings.Contains(got, "UUID") {
			t.Errorf("bookkeeping was shown: %s", got)
		}
	}
	l := log()
	wantIn(t, l, "start HOME=/nonexistent X=\n", `"name":"ds_get_metadata"`, `"path":"/iplant/home/shared/x"`, "notifications/initialized")
	if n := strings.Count(l, "start "); n != 1 {
		t.Errorf("started %d times", n)
	}
}

func TestMesaFindAndVocabulary(t *testing.T) {
	m, log := fakeMCP(t, reply(`{"matching_entries":[{"path":"/a"},{"path":"/b"}],"results":[{"label":"soil","curie":"ENVO:1","iri":"http://x","description":"d"}]}`, "false"))
	wantIn(t, mesaTool(m, context.Background(), "mesa_find_by_metadata", map[string]any{"attribute": "subject", "value": "soil"}), `"total":2`, `"/b"`)
	wantIn(t, mesaTool(m, context.Background(), "mesa_vocabulary", map[string]any{"term": "soil", "ontology": "ENVO"}), `"id":"ENVO:1"`)
	wantIn(t, log(), `"ontology_id":"envo"`)
	for _, a := range []map[string]any{{"term": strings.Repeat("x", 61)}, {}, {"term": "a b c d e f"}, {"term": "key=1/2"}, {"term": "a\nb"}, {"term": "soil", "ontology": "a/b"}} {
		wantIn(t, mesaTool(m, context.Background(), "mesa_vocabulary", a), `"error"`)
	}
	wantIn(t, mesaTool(m, context.Background(), "mesa_find_by_metadata", map[string]any{"attribute": "x"}), `"error"`)
	wantIn(t, mesaTool(m, context.Background(), "mesa_metadata", map[string]any{"path": "../x"}), `"error"`)
}

func TestMesaErrors(t *testing.T) {
	m, _ := fakeMCP(t, reply(`{"error":{"message":"not within the caller's paths"}}`, "true"))
	wantIn(t, mesaTool(m, context.Background(), "mesa_metadata", map[string]any{"path": "/x"}), "not within")
	wantIn(t, mesaTool(&mcpServer{command: "/nonexistent/mcp"}, context.Background(), "mesa_metadata", map[string]any{"path": "/x"}), "not available")
}

func TestMesaStartsAgain(t *testing.T) {
	// Never answers a call: the call times out and the next one gets a new process.
	m, log := fakeMCP(t, ":")
	for range 2 {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		wantIn(t, mesaTool(m, ctx, "mesa_metadata", map[string]any{"path": "/x"}), "in time")
		cancel()
	}
	if n := strings.Count(log(), "start "); n != 2 {
		t.Errorf("started %d times", n)
	}
	m, log = fakeMCP(t, "exit 1")
	for range 2 {
		wantIn(t, mesaTool(m, context.Background(), "mesa_metadata", map[string]any{"path": "/x"}), "not available")
	}
	if n := strings.Count(log(), "start "); n != 2 {
		t.Errorf("after an exit: started %d times", n)
	}
}

func TestMesaToolsAreOfferedOnlyWithTheServer(t *testing.T) {
	c := &script{says: []string{event(`{"content":"x"}`, `"stop"`) + done}}
	ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...)
	if strings.Contains(c.got[0], "mesa_") {
		t.Error("mesa tools without RGIS_MESA_MCP")
	}
	e := newEnv(t, "RGIS_OLLAMA_URL", "http://127.0.0.1:1", "RGIS_MESA_MCP", "/x")
	cfg, _ := loadConfig(lookupMap(e.vars))
	s := newServer(cfg)
	_, _, ok := s.withTools([]byte(assistantChat))
	if !ok || len(s.tools) != 6 || !strings.Contains(s.guide(), "mesa_vocabulary") {
		t.Errorf("%d tools", len(s.tools))
	}
	for _, tool := range s.tools {
		if !json.Valid([]byte(tool.params)) {
			t.Errorf("%s: params are not JSON", tool.name)
		}
	}
}

func TestToolCallsAreLimitedPerRequest(t *testing.T) {
	m, log := fakeMCP(t, reply(`{"results":[]}`, "false"))
	c := &script{says: []string{callEvent("mesa_vocabulary", `{"term":"soil"}`) + event("{}", `"tool_calls"`) + done}}
	e := ollamaEnv(t, c.serve)
	e.vars["RGIS_MESA_MCP"] = m.command
	e.restart()
	e.do("POST", chat, []byte(assistantChat), jsonType...)
	if n := strings.Count(log(), "tools/call"); n != 3 {
		t.Errorf("%d lookups went out", n)
	}
	wantIn(t, c.got[len(c.got)-1], "used too often")

	one := `{"index":%d,"id":"c%d","function":{"name":"datastore_list","arguments":"{}"}}`
	var many []string
	for i := range 40 {
		many = append(many, strings.ReplaceAll(one, "%d", strconv.Itoa(i)))
	}
	c = &script{says: []string{event(`{"tool_calls":[`+strings.Join(many, ",")+`]}`, `"tool_calls"`) + done, event(`{"content":"x"}`, `"stop"`) + done}}
	got := ollamaEnv(t, c.serve).do("POST", chat, []byte(assistantChat), jsonType...).Body.String()
	if n := strings.Count(got, "› Listed"); n != toolCalls {
		t.Errorf("%d calls were run", n)
	}
}
