package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// onErr is a context that runs hook on its first Err call.
type onErr struct {
	context.Context
	hook func()
	once sync.Once
}

func (c *onErr) Err() error {
	c.once.Do(c.hook)
	return c.Context.Err()
}

func TestDeleteCLIContinuesAfterAFailedSessionAndExitsNonZero(t *testing.T) {
	dir, _ := cliDir(t)
	const other = "55555555-0000-4000-8000-000000000005"
	b, _ := os.ReadFile(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl"))
	os.MkdirAll(filepath.Join(dir, "projects", "-tmp-y"), 0o755)
	otherPath := filepath.Join(dir, "projects", "-tmp-y", other+".jsonl")
	if err := os.WriteFile(otherPath, []byte(strings.ReplaceAll(string(b), cliSession, other)), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := &onErr{Context: t.Context(), hook: func() {
		rec := fmt.Sprintf(`{"pid":%d,"sessionId":%q,"startedAt":%d}`, os.Getpid(), cliSession, time.Now().UnixMilli())
		os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
		os.WriteFile(filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"), []byte(rec), 0o644)
	}}
	var err error
	out := captureStdout(t, func() {
		err = deleteCLI(ctx, dir, scanDir(t, dir), []string{"-tmp-x/" + cliSession, "-tmp-y/" + other}, "", false, true)
	})
	if err == nil {
		t.Error("a failed session must make the command fail")
	}
	if _, e := os.Stat(filepath.Join(dir, "projects", "-tmp-x", cliSession+".jsonl")); e != nil {
		t.Error("the session that became live was deleted")
	}
	if _, e := os.Stat(otherPath); e == nil {
		t.Error("the remaining session was not attempted")
	}
	if !strings.Contains(out, "failed "+cliSession) || !strings.Contains(out, "in total") {
		t.Errorf("output = %q", out)
	}
}
