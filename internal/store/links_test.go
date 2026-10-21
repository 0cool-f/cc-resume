package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	idParent = "11111111-0000-4000-8000-000000000001"
	idNext   = "22222222-0000-4000-8000-000000000002"
	idFork   = "33333333-0000-4000-8000-000000000003"
)

// writeSession creates projects/-p/<id>.jsonl with the given lines.
func writeSession(t *testing.T, dir, id string, lines ...string) string {
	t.Helper()
	proj := filepath.Join(dir, "projects", "-p")
	if err := os.MkdirAll(proj, 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(proj, id+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func userLine(text string) string {
	return `{"type":"user","timestamp":"2026-06-01T10:00:00.000Z","cwd":"/tmp/p","message":{"role":"user","content":"` + text + `"}}`
}

func TestSubagentsFromMeta(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent, userLine("go"))
	sub := filepath.Join(filepath.Dir(path), idParent, "subagents")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "agent-aaa111.jsonl"), []byte("{}\n"), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-aaa111.meta.json"),
		[]byte(`{"agentType":"Explore","description":"Map the repo","toolUseId":"toolu_1","isFork":false}`), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-bbb222.jsonl"), []byte("{}\n"), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-bbb222.meta.json"),
		[]byte(`{"agentType":"fork","description":"Try it","name":"worker","isFork":true}`), 0o644)

	s := scan(t, dir)[idParent]
	if s.Subagents != 2 {
		t.Fatalf("Subagents = %d", s.Subagents)
	}
	agents := ListSubagents(s)
	if len(agents) != 2 {
		t.Fatalf("agents = %+v", agents)
	}
	byID := map[string]Subagent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	a := byID["aaa111"]
	if a.Type != "Explore" || a.Description != "Map the repo" || a.ToolUseID != "toolu_1" || a.Label() != "Explore" {
		t.Errorf("meta agent = %+v", a)
	}
	b := byID["bbb222"]
	if !b.IsFork || b.Name != "worker" || b.Label() != "worker" {
		t.Errorf("fork agent = %+v", b)
	}
}

func TestSubagentsFromParentCalls(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idParent,
		userLine("go"),
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"toolu_9","name":"Agent","input":{"description":"Inventory buckets","subagent_type":"general-purpose","prompt":"x"}}]}}`,
		`{"type":"user","toolUseResult":{"agentId":"ccc333","status":"async_launched"},"message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_9","content":"ok"}]}}`)
	sub := filepath.Join(filepath.Dir(path), idParent, "subagents")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "agent-ccc333.jsonl"), []byte("{}\n"), 0o644)
	os.WriteFile(filepath.Join(sub, "agent-ddd444.jsonl"), []byte("{}\n"), 0o644)

	agents := ListSubagents(scan(t, dir)[idParent])
	byID := map[string]Subagent{}
	for _, a := range agents {
		byID[a.ID] = a
	}
	if a := byID["ccc333"]; a.Type != "general-purpose" || a.Description != "Inventory buckets" {
		t.Errorf("linked agent = %+v", a)
	}
	if a := byID["ddd444"]; a.Description != "" || a.Label() != "agent-ddd444" {
		t.Errorf("unlinked agent = %+v", a)
	}
}

func TestChainLinksForwardAndReverse(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("one"),
		`{"type":"continued-in","timestamp":"2026-06-01T11:00:00.000Z","sessionId":"`+idParent+`","continuedInSessionId":"`+idNext+`"}`,
		`{"type":"continued-in","timestamp":"2026-06-01T11:00:01.000Z","sessionId":"`+idParent+`","continuedInSessionId":"`+idNext+`"}`)
	writeSession(t, dir, idNext, userLine("two"))
	writeSession(t, dir, idFork, userLine("three"),
		`{"type":"fork-context-ref","agentId":"x","parentSessionId":"`+idParent+`","parentLastUuid":"u","contextLength":3}`,
		`{"type":"continued-in","sessionId":"`+idFork+`","continuedInSessionId":"99999999-0000-4000-8000-000000000009"}`)
	m := scan(t, dir)
	var all []Session
	for _, s := range m {
		all = append(all, s)
	}

	type want struct {
		kind  LinkKind
		id    string
		found bool
	}
	check := func(id string, wants ...want) {
		t.Helper()
		links := ChainLinks(all, m[id])
		if len(links) != len(wants) {
			t.Fatalf("%s: links = %+v, want %d", id[:8], links, len(wants))
		}
		for i, w := range wants {
			if links[i].Kind != w.kind || links[i].ID != w.id || links[i].Found != w.found {
				t.Errorf("%s: link %d = %+v, want %+v", id[:8], i, links[i], w)
			}
		}
	}
	check(idParent, want{LinkContinuedIn, idNext, true}, want{LinkForkedInto, idFork, true})
	check(idNext, want{LinkContinuedFrom, idParent, true})
	check(idFork, want{LinkContinuedIn, "99999999-0000-4000-8000-000000000009", false}, want{LinkForkedFrom, idParent, true})
	if l := ChainLinks(all, m[idParent])[0]; l.Title != "two" {
		t.Errorf("link title = %q", l.Title)
	}
}

func TestChainLinksSurviveCache(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("one"),
		`{"type":"continued-in","sessionId":"`+idParent+`","continuedInSessionId":"`+idNext+`"}`)
	cache := filepath.Join(t.TempDir(), "index.json")
	for i := range 2 {
		list, err := Scan(Options{ClaudeDir: dir, CacheFile: cache})
		if err != nil {
			t.Fatal(err)
		}
		if len(list) != 1 || len(list[0].ContinuedIn) != 1 || list[0].ContinuedIn[0] != idNext {
			t.Fatalf("pass %d: %+v", i, list)
		}
	}
}

// An index cache written before chain links were parsed carries entries that
// match the files by size and mtime but lack the links; the cache version
// must make Scan discard them.
func TestChainLinksIgnoreCacheWithoutLinks(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("one"),
		`{"type":"continued-in","sessionId":"`+idParent+`","continuedInSessionId":"`+idNext+`"}`)
	writeSession(t, dir, idNext, userLine("two"))
	cache := filepath.Join(t.TempDir(), "index.json")
	if _, err := Scan(Options{ClaudeDir: dir, CacheFile: cache}); err != nil {
		t.Fatal(err)
	}
	// Rewrite the cache as the previous version stored it: no link fields.
	b, err := os.ReadFile(cache)
	if err != nil {
		t.Fatal(err)
	}
	var raw struct {
		Version int                       `json:"version"`
		Entries map[string]map[string]any `json:"entries"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	raw.Version = cacheVersion - 1
	for _, e := range raw.Entries {
		delete(e["parsed"].(map[string]any), "ContinuedIn")
		delete(e["parsed"].(map[string]any), "ForkOf")
	}
	b, _ = json.Marshal(raw)
	if err := os.WriteFile(cache, b, 0o644); err != nil {
		t.Fatal(err)
	}

	list, err := Scan(Options{ClaudeDir: dir, CacheFile: cache})
	if err != nil {
		t.Fatal(err)
	}
	var parent Session
	for _, s := range list {
		if s.ID == idParent {
			parent = s
		}
	}
	links := ChainLinks(list, parent)
	if len(links) != 1 || links[0].Kind != LinkContinuedIn || links[0].ID != idNext || !links[0].Found {
		t.Fatalf("links after a stale cache = %+v", links)
	}
}
