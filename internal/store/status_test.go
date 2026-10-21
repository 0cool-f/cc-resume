package store

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	idStub  = "44444444-0000-4000-8000-000000000004"
	idEmpty = "55555555-0000-4000-8000-000000000005"
)

func metaLines() []string {
	return []string{
		`{"type":"ai-title","aiTitle":"Just a title","sessionId":"` + idStub + `"}`,
		`{"type":"agent-name","agentName":"worker","sessionId":"` + idStub + `"}`,
	}
}

func TestStubEmptyNormalDetection(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idStub, metaLines()...)
	// Only an injected user record: a conversation record, but no real prompt.
	writeSession(t, dir, idEmpty,
		`{"type":"user","timestamp":"2026-06-01T10:00:00.000Z","cwd":"/tmp/p","message":{"role":"user","content":"<command-name>/clear</command-name>"}}`)
	writeSession(t, dir, idParent, userLine("hello"))
	m := scan(t, dir)

	stub := m[idStub]
	if !stub.Stub || stub.Prompts != 0 || stub.Status() != StatusStub {
		t.Errorf("stub = %+v status %v", stub, stub.Status())
	}
	if len(stub.MetaTypes) != 2 || stub.MetaTypes[0] != "ai-title" || stub.MetaTypes[1] != "agent-name" {
		t.Errorf("MetaTypes = %v", stub.MetaTypes)
	}
	empty := m[idEmpty]
	if empty.Stub || empty.Prompts != 0 || empty.Status() != StatusEmpty || empty.MetaTypes != nil {
		t.Errorf("empty = %+v status %v", empty, empty.Status())
	}
	normal := m[idParent]
	if normal.Stub || normal.Status() != StatusNormal {
		t.Errorf("normal = %+v status %v", normal, normal.Status())
	}
}

func TestStatusPriority(t *testing.T) {
	cases := []struct {
		s    Session
		want Status
	}{
		{Session{Live: true, Stub: true, Continued: true}, StatusLive},
		{Session{Stub: true, Continued: true}, StatusStub},
		{Session{Prompts: 0, Continued: true}, StatusEmpty},
		{Session{Prompts: 2, Continued: true}, StatusContinued},
		{Session{Prompts: 2}, StatusNormal},
	}
	for i, c := range cases {
		if got := c.s.Status(); got != c.want {
			t.Errorf("case %d: %v, want %v", i, got, c.want)
		}
	}
}

func TestContinuedNeedsExistingTarget(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("one"),
		`{"type":"continued-in","sessionId":"`+idParent+`","continuedInSessionId":"`+idNext+`"}`)
	writeSession(t, dir, idNext, userLine("two"))
	writeSession(t, dir, idFork, userLine("three"),
		`{"type":"continued-in","sessionId":"`+idFork+`","continuedInSessionId":"99999999-0000-4000-8000-000000000009"}`)
	m := scan(t, dir)
	if !m[idParent].Continued || m[idParent].Status() != StatusContinued {
		t.Errorf("parent not continued: %+v", m[idParent])
	}
	if m[idNext].Continued || m[idFork].Continued {
		t.Error("a session without an existing target must not be continued")
	}
	if l := ChainLinks([]Session{m[idParent], m[idNext]}, m[idParent]); len(l) != 1 || l[0].Status != StatusNormal || !l[0].Found {
		t.Errorf("links = %+v", l)
	}
}

func TestLinkStatusOfEmptyTarget(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idParent, userLine("one"),
		`{"type":"continued-in","sessionId":"`+idParent+`","continuedInSessionId":"`+idStub+`"}`)
	writeSession(t, dir, idStub, metaLines()...)
	m := scan(t, dir)
	all := []Session{m[idParent], m[idStub]}
	if l := ChainLinks(all, m[idParent]); len(l) != 1 || l[0].Status != StatusStub {
		t.Errorf("forward link = %+v", l)
	}
	if l := ChainLinks(all, m[idStub]); len(l) != 1 || l[0].Kind != LinkContinuedFrom || l[0].Status != StatusContinued {
		t.Errorf("reverse link = %+v", l)
	}
}

func TestStatusSurvivesCache(t *testing.T) {
	dir := t.TempDir()
	writeSession(t, dir, idStub, metaLines()...)
	cache := filepath.Join(t.TempDir(), "index.json")
	for i := range 2 {
		list, err := Scan(Options{ClaudeDir: dir, CacheFile: cache})
		if err != nil || len(list) != 1 || !list[0].Stub || len(list[0].MetaTypes) != 2 {
			t.Fatalf("pass %d: %+v %v", i, list, err)
		}
	}
}

func TestRulesEmptyIncludesStubAndContinued(t *testing.T) {
	all := []Session{
		{ID: "stub", Stub: true},
		{ID: "empty", Prompts: 0},
		{ID: "cont", Prompts: 3, Continued: true},
		{ID: "plain", Prompts: 3},
	}
	if res := ApplyRule(all, Rule{Empty: true}, rulesNow); len(res.IDs) != 2 || res.IDs[0] != "stub" || res.IDs[1] != "empty" {
		t.Errorf("empty rule = %v", res.IDs)
	}
	if res := ApplyRule(all, Rule{Continued: true}, rulesNow); len(res.IDs) != 1 || res.IDs[0] != "cont" {
		t.Errorf("continued rule = %v", res.IDs)
	}
	if !(Rule{Continued: true}).Enabled() {
		t.Error("continued alone must enable the rule")
	}
}

func TestSizeBreakdown(t *testing.T) {
	dir := t.TempDir()
	path := writeSession(t, dir, idStub, metaLines()...)
	sub := filepath.Join(filepath.Dir(path), idStub, "subagents")
	os.MkdirAll(sub, 0o755)
	os.WriteFile(filepath.Join(sub, "agent-a.jsonl"), make([]byte, 1000), 0o644)
	fh := filepath.Join(dir, "file-history", idStub)
	os.MkdirAll(fh, 0o755)
	os.WriteFile(filepath.Join(fh, "x@v1"), make([]byte, 5000), 0o644)
	s := scan(t, dir)[idStub]
	parts := SizeBreakdown(dir, s, nil)
	if len(parts) != 3 || parts[0].Label != "file-history" || parts[0].Bytes != 5000 || parts[1].Label != "subagents" || parts[2].Label != "jsonl" {
		t.Errorf("parts = %+v", parts)
	}
	var sum int64
	for _, p := range parts {
		sum += p.Bytes
	}
	if sum != s.Bytes {
		t.Errorf("parts sum %d, session size %d", sum, s.Bytes)
	}
}
