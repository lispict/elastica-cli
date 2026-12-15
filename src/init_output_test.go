package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A writer can silently accept only part of the prompt. This cannot be
// induced reliably at the process boundary by closing a pipe.
func TestInitShortPromptRollsBack(t *testing.T) {
	source := t.TempDir()
	if err := os.CopyFS(filepath.Join(source, "elastica"), os.DirFS("../elastica")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q", "--template="},
		{"add", "-f", "elastica"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "fixture"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = source
		cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1"}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}

	t.Chdir(t.TempDir())
	var stderr bytes.Buffer
	sink := outputFunc(func(p []byte) (int, error) { return len(p) - 1, nil })
	rc := run([]string{"init", "--from", source}, sink, &stderr)
	var d Diagnostic
	if rc != 1 || json.Unmarshal(stderr.Bytes(), &d) != nil ||
		d.Code != "IO_ERROR" || !strings.Contains(d.Message, io.ErrShortWrite.Error()) {
		t.Fatalf("exit %d, stderr %q", rc, stderr.String())
	}
	if entries, err := os.ReadDir("."); err != nil || len(entries) != 0 {
		t.Fatalf("after rollback: %v, %v", entries, err)
	}
}
