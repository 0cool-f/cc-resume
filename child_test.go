package main

import (
	"bytes"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRunChildPassesArgsCwdAndExitCode(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses a shell script")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "fake-claude")
	script := "#!/bin/sh\npwd\necho \"$@\"\nread line; echo \"in:$line\"\nexit 7\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	cwd, _ := filepath.EvalSymlinks(t.TempDir())
	var out bytes.Buffer
	code, err := runChild(bin, cwd, "abc", strings.NewReader("hello\n"), &out, &out)
	if err != nil || code != 7 {
		t.Fatalf("code %d, err %v", code, err)
	}
	if got, want := out.String(), cwd+"\n--resume abc\nin:hello\n"; got != want {
		t.Errorf("output %q, want %q", got, want)
	}
	if _, err := runChild(filepath.Join(dir, "absent"), cwd, "abc", nil, &out, &out); err == nil {
		t.Error("a missing executable was not reported")
	}
}
