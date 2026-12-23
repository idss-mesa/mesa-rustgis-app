// Copyright The MESA RustGIS App authors
// SPDX-License-Identifier: Apache-2.0

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"sync"
)

// mcpServer is an MCP server run as a child process and spoken to over its
// standard streams, one call at a time. It starts with the first call, and
// again after a failure.
type mcpServer struct {
	command string
	mu      sync.Mutex
	cmd     *exec.Cmd
	in      io.WriteCloser
	lines   chan []byte
	id      int
}

const mcpLine = 8 << 20

func (m *mcpServer) start(ctx context.Context) error {
	cmd := exec.Command(m.command)
	// Nothing of this server's environment goes along. Without a home there is no iRODS login to
	// find, so the server is the anonymous user and sees public data only.
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/nonexistent", "LANG=C.UTF-8", "PYTHONDONTWRITEBYTECODE=1"}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	lines := make(chan []byte, 16)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(nil, mcpLine)
		for sc.Scan() {
			lines <- append([]byte(nil), sc.Bytes()...)
		}
		close(lines)
		_ = cmd.Process.Kill()
		_, _ = io.Copy(io.Discard, stdout)
		_ = cmd.Wait()
	}()
	m.cmd, m.in, m.lines = cmd, in, lines
	if _, err := m.request(ctx, "initialize", map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "rgis-host", "version": "1"}}); err != nil {
		return err
	}
	return m.send(map[string]any{"jsonrpc": "2.0", "method": "notifications/initialized"})
}

func (m *mcpServer) stop() {
	if m.cmd == nil {
		return
	}
	_ = m.in.Close()
	_ = m.cmd.Process.Kill()
	go func(lines chan []byte) {
		for range lines { // lets the reader end
		}
	}(m.lines)
	m.cmd = nil
}

func (m *mcpServer) send(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = m.in.Write(append(b, '\n'))
	return err
}

func (m *mcpServer) request(ctx context.Context, method string, params any) (json.RawMessage, error) {
	m.id++
	if err := m.send(map[string]any{"jsonrpc": "2.0", "id": m.id, "method": method, "params": params}); err != nil {
		return nil, err
	}
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case line, ok := <-m.lines:
			if !ok {
				return nil, errors.New("the server stopped")
			}
			var r struct {
				ID     *int            `json:"id"`
				Method string          `json:"method"`
				Result json.RawMessage `json:"result"`
				Error  *struct {
					Message string `json:"message"`
				} `json:"error"`
			}
			if json.Unmarshal(line, &r) != nil || r.Method != "" || r.ID == nil || *r.ID != m.id {
				continue // a log line or a notification
			}
			if r.Error != nil {
				return nil, fmt.Errorf("%s: %s", method, r.Error.Message)
			}
			return r.Result, nil
		}
	}
}

// call runs one tool and decodes its structured result into v. A call that is
// not answered in time takes the server with it: there is no other way to end
// a search it is in.
func (m *mcpServer) call(ctx context.Context, tool string, args map[string]any, v any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.cmd == nil {
		if err := m.start(ctx); err != nil {
			m.stop()
			return err
		}
	}
	raw, err := m.request(ctx, "tools/call", map[string]any{"name": tool, "arguments": args})
	if err != nil {
		m.stop()
		return err
	}
	var r struct {
		IsError    bool            `json:"isError"`
		Structured json.RawMessage `json:"structuredContent"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if r.IsError {
		var e struct{ Error struct{ Message string } }
		_ = json.Unmarshal(r.Structured, &e)
		return toolFailure(cut(e.Error.Message, 300))
	}
	return json.Unmarshal(r.Structured, v)
}

// toolFailure is an error the tool itself reports, worth showing the model.
type toolFailure string

func (e toolFailure) Error() string { return string(e) }

func mesaError(err error) any {
	var f toolFailure
	switch {
	case errors.As(err, &f) && f != "":
		return toolError(string(f))
	case errors.Is(err, context.DeadlineExceeded):
		return toolError("no answer in time; try something more exact")
	}
	return toolError("the MESA tools are not available now")
}

func cut(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

// typedKey holds, in a tool's context, the words the user typed (typedWords).
type typedKey struct{}

var wordRE = regexp.MustCompile(`[\pL\pN]+`)

// typedWords collects the words the user typed in this conversation, and
// reports false when there is no telling. RustGIS puts more into a user's
// message: the map's description, mentioned layers and, once a conversation
// is long, a summary, all of which can hold what a file says. They come before
// the user's text, each closed by a tag. In a subagent's conversation the task
// is the model's text; only the main assistant is offered RustGIS's delegate.
func typedWords(tools, messages []json.RawMessage) (map[string]bool, bool) {
	main := false
	for _, t := range tools {
		main = main || toolName(t) == "delegate"
	}
	if !main {
		return nil, false
	}
	words := map[string]bool{}
	for _, raw := range messages {
		var m struct {
			Role    string
			Content json.RawMessage
		}
		if json.Unmarshal(raw, &m) != nil || m.Role != "user" {
			continue
		}
		var text string
		if json.Unmarshal(m.Content, &text) != nil {
			var parts []struct{ Text string }
			_ = json.Unmarshal(m.Content, &parts)
			for _, p := range parts {
				text += p.Text + "\n"
			}
		}
		for _, tag := range []string{"summary of the earlier conversation>", "map>", "mentioned_layers>"} {
			if i := strings.LastIndex(text, "</"+tag); i >= 0 {
				text = text[i+2+len(tag):]
			} else if strings.Contains(text, "<"+tag) {
				text = ""
			}
		}
		for _, w := range wordRE.FindAllString(strings.ToLower(text), -1) {
			words[w] = true
		}
	}
	return words, true
}

// typed reports whether the user typed every word of term, give or take a
// plural s. mesa_vocabulary sends its term to the internet without asking, so
// this is what keeps a misled model from sending a file's content there.
func typed(ctx context.Context, term string) bool {
	words, _ := ctx.Value(typedKey{}).(map[string]bool)
	found := wordRE.FindAllString(strings.ToLower(term), -1)
	for _, w := range found {
		if !words[w] && !words[w+"s"] && !words[strings.TrimSuffix(w, "s")] {
			return false
		}
	}
	return len(found) > 0 && len(found) <= 5
}

var ontologies = []string{"agro", "bco", "chebi", "envo", "foodon", "go", "ncbitaxon", "obi", "pato", "po", "uo"}

const mesaGuide = `

mesa_metadata and mesa_find_by_metadata read the metadata (attribute and value pairs) of public Data Store data; they cannot see private data. mesa_vocabulary finds the standard scientific term for a word. It asks a public web service, so it takes only words the user typed.`

// mesaTools are the three of mesa-mcp's tools (github.com/idss-mesa/mesa-mcp)
// that help in a GIS and only read. Its others are not reachable.
func mesaTools(m *mcpServer) []hostTool {
	return []hostTool{{
		name:        "mesa_metadata",
		description: "Read the metadata of a public file or folder in the CyVerse Data Store, such as its title, subject, creator, licence or DOI.",
		params:      `{"type":"object","properties":{"path":{"type":"string","description":"Absolute path, e.g. /iplant/home/shared/commons_repo/curated/NAME"}},"required":["path"]}`,
		note:        func(a map[string]any) string { return "Read the metadata of " + str(a, "path") },
		run: func(ctx context.Context, _ *http.Request, a map[string]any) any {
			p := toolPath(str(a, "path"))
			if !validPath(p) {
				return toolError(errBadPath.msg)
			}
			var r struct {
				AVUs []struct{ Attribute, Value, Unit string }
			}
			if err := m.call(ctx, "ds_get_metadata", map[string]any{"path": p}, &r); err != nil {
				return mesaError(err)
			}
			type avu struct {
				Attribute string `json:"attribute"`
				Value     string `json:"value"`
				Unit      string `json:"unit,omitempty"`
			}
			out := []avu{}
			for _, x := range r.AVUs {
				// CyVerse's own bookkeeping: identifiers, and the names of the project's members.
				if !strings.HasPrefix(strings.ToLower(x.Attribute), "ipc") && len(out) < 60 {
					out = append(out, avu{x.Attribute, cut(x.Value, 400), x.Unit})
				}
			}
			if len(out) == 0 {
				return map[string]any{"path": p, "metadata": out, "note": "This has no descriptive metadata. Look for a readme file in the folder."}
			}
			return map[string]any{"path": p, "metadata": out}
		},
	}, {
		name:        "mesa_find_by_metadata",
		description: "Find public Data Store files and folders whose metadata has exactly this attribute and value. Capital letters matter. To search by name use datastore_find.",
		params:      `{"type":"object","properties":{"attribute":{"type":"string","description":"e.g. subject"},"value":{"type":"string","description":"The exact value"}},"required":["attribute","value"]}`,
		note: func(a map[string]any) string {
			return "Searched public metadata for " + str(a, "attribute") + " = " + str(a, "value")
		},
		run: func(ctx context.Context, _ *http.Request, a map[string]any) any {
			attribute, value := str(a, "attribute"), str(a, "value")
			if attribute == "" || value == "" {
				return toolError("attribute and value are required")
			}
			var r struct {
				Entries []struct{ Path string } `json:"matching_entries"`
			}
			if err := m.call(ctx, "ds_search_metadata", map[string]any{"attribute": attribute, "value": value}, &r); err != nil {
				return mesaError(err)
			}
			paths := []string{}
			for _, e := range r.Entries[:min(len(r.Entries), 50)] {
				paths = append(paths, e.Path)
			}
			return map[string]any{"total": len(r.Entries), "paths": paths}
		},
	}, {
		name:        "mesa_vocabulary",
		typedOnly:   true,
		description: "Look up standard scientific terms (ENVO and other ontologies) for a word: label, identifier, definition. Uses a public web service.",
		params:      `{"type":"object","properties":{"term":{"type":"string","description":"One to five words from the user's message, e.g. soil moisture"},"ontology":{"type":"string","enum":["` + strings.Join(ontologies, `","`) + `"],"description":"Only this ontology"}},"required":["term"]}`,
		note: func(a map[string]any) string {
			return "Asked the EBI ontology service for “" + cut(str(a, "term"), 80) + "”"
		},
		run: func(ctx context.Context, _ *http.Request, a map[string]any) any {
			term := str(a, "term")
			if !typed(ctx, term) {
				return toolError("term must be one to five words the user typed; ask the user which word to look up")
			}
			// Only the words go out, not what stands between them.
			term = strings.Join(wordRE.FindAllString(term, -1), " ")
			args := map[string]any{"query": term, "size": 8}
			if o := strings.ToLower(str(a, "ontology")); o != "" {
				if !slices.Contains(ontologies, o) {
					return toolError("ontology must be one of " + strings.Join(ontologies, ", "))
				}
				args["ontology_id"] = o
			}
			var r struct {
				Results []struct{ Label, IRI, Curie, Description, OntologyID string }
			}
			if err := m.call(ctx, "mesa_ols_search_terms", args, &r); err != nil {
				return mesaError(err)
			}
			out := []map[string]string{}
			for _, t := range r.Results[:min(len(r.Results), 8)] {
				out = append(out, map[string]string{"label": t.Label, "id": t.Curie, "iri": t.IRI, "definition": cut(t.Description, 300)})
			}
			return map[string]any{"terms": out}
		},
	}}
}
