package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

type outputFunc func([]byte) (int, error)

func (f outputFunc) Write(p []byte) (int, error) { return f(p) }

func cliFixture(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	if out, err := exec.Command("git", "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %v (%s)", err, out)
	}
	f := closedFixture("")
	f[activePath].Data = bytes.Replace(f[activePath].Data, []byte("outcome: deferred"), []byte("outcome: accepted"), 1)
	for name, row := range f {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, row.Data, 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIOutputFailure(t *testing.T) {
	cliFixture(t)
	sinkError := errors.New("test output sink failed")
	for _, mode := range []struct {
		name string
		args []string
	}{
		{"basic", []string{"check", "."}},
		{"details", []string{"check", ".", "--details"}},
		{"project", []string{"check", ".", "--project"}},
		{"issues", []string{"issues", "."}},
		{"history", []string{"history", ".", "I"}},
		{"review", []string{"review", ".", "I", "a", rev}},
		{"archive-text", []string{"archive", "I", "--dry-run"}},
		{"archive-json", []string{"archive", "I", "--dry-run", "--json"}},
	} {
		t.Run(mode.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if rc := run(mode.args, &stdout, &stderr); rc != 0 || stderr.Len() != 0 || stdout.Len() == 0 {
				t.Fatalf("normal output: exit %d, stdout %q, stderr %q", rc, stdout.String(), stderr.String())
			}
			if mode.name != "archive-text" && !json.Valid(stdout.Bytes()) {
				t.Fatalf("normal output not JSON: %q", stdout.String())
			}
			for _, sink := range []struct {
				name string
				f    outputFunc
				err  error
			}{
				{"error", func([]byte) (int, error) { return 0, sinkError }, sinkError},
				{"silent-short-write", func(p []byte) (int, error) { return len(p) - 1, nil }, io.ErrShortWrite},
			} {
				t.Run(sink.name, func(t *testing.T) {
					stderr.Reset()
					calls := 0
					out := outputFunc(func(p []byte) (int, error) {
						calls++
						return sink.f(p)
					})
					var d Diagnostic
					rc := run(mode.args, out, &stderr)
					if rc != 1 || calls != 1 || json.Unmarshal(stderr.Bytes(), &d) != nil ||
						d.Code != "IO_ERROR" || !strings.Contains(d.Message, sink.err.Error()) {
						t.Fatalf("failed output: exit %d, writes %d, stderr %q", rc, calls, stderr.String())
					}
				})
			}
		})
	}
}

func TestCLIOutputDoesNotChangeOtherFailures(t *testing.T) {
	cliFixture(t)
	for _, tc := range []struct {
		args []string
		rc   int
		code string
	}{
		{[]string{"history", "."}, 2, ""},
		{[]string{"archive", "--dry-run"}, 2, ""},
		{[]string{"review", ".", "I", "missing", rev}, 1, "MISSING_DECISION"},
	} {
		var stderr bytes.Buffer
		stdout := outputFunc(func(p []byte) (int, error) {
			t.Fatalf("unexpected stdout: %q", p)
			return 0, nil
		})
		rc := run(tc.args, stdout, &stderr)
		if rc != tc.rc {
			t.Fatalf("run(%v): exit %d, stderr %q", tc.args, rc, stderr.String())
		}
		if tc.code == "" && !strings.HasPrefix(stderr.String(), "Usage:") {
			t.Fatalf("run(%v): expected usage, got %q", tc.args, stderr.String())
		}
		if tc.code != "" {
			var d Diagnostic
			if json.Unmarshal(stderr.Bytes(), &d) != nil || d.Code != tc.code {
				t.Fatalf("run(%v): unexpected diagnostic %q", tc.args, stderr.String())
			}
		}
	}
	var stdout, stderr bytes.Buffer
	rc := run([]string{"archive", "missing", "--dry-run", "--json"}, &stdout, &stderr)
	var p preview
	if rc != 1 || stderr.Len() != 0 || json.Unmarshal(stdout.Bytes(), &p) != nil || p.Result != "blocked" ||
		len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != "UNKNOWN_ISSUE" {
		t.Fatalf("blocked archive: exit %d, stdout %q, stderr %q", rc, stdout.String(), stderr.String())
	}
}

func TestCLIHelpAndUsage(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, tc := range []struct {
		args []string
		exit int
	}{
		{[]string{"-h"}, 0},
		{[]string{"--help"}, 0},
		{[]string{"archive", "-h"}, 0},
		{[]string{"archive", "--help"}, 0},
		{nil, 2},
		{[]string{"--unknown"}, 2},
		{[]string{"--project", "."}, 2},
		{[]string{"check", ".", "--project", "--details"}, 2},
		{[]string{"."}, 2},
		{[]string{"does-not-exist", "--project"}, 2},
		{[]string{"issues", ".", "--details"}, 2},
		{[]string{"review", ".", "I", "first"}, 2},
		{[]string{"archive", "ID"}, 2},
		{[]string{"archive", "ID", "--json", "--dry-run"}, 2},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			got := run(tc.args, &stdout, &stderr)
			if got != tc.exit {
				t.Fatalf("exit = %d, want %d; stderr = %q", got, tc.exit, stderr.String())
			}
			if tc.exit == 0 && (!strings.HasPrefix(stdout.String(), "Usage:") || stderr.Len() != 0) {
				t.Fatalf("help stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
			if tc.exit == 2 && (!strings.HasPrefix(stderr.String(), "Usage:") || stdout.Len() != 0) {
				t.Fatalf("error stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
			if len(tc.args) == 1 && isHelp(tc.args) {
				for _, fragment := range []string{"--details", "--project", "check ROOT", "issues ROOT", "history ROOT ID", "review ROOT ISSUE KEY REVISION", "archive ISSUE_ID --dry-run", "Examples:"} {
					if !strings.Contains(stdout.String(), fragment) {
						t.Errorf("help lacks %q", fragment)
					}
				}
			}
		})
	}
}
