package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitDevelopmentProfile(t *testing.T) {
	source := map[string][]byte{}
	for _, name := range initSourcePaths {
		b, err := os.ReadFile(filepath.Join("..", name))
		if err != nil {
			t.Fatal(err)
		}
		source[name] = b
	}
	revision := strings.Repeat("a", 40)
	project, err := buildInitProject(revision, source)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(project, []byte("target:")) != 8 || !bytes.Contains(project, []byte("]("+developmentGuide+")")) {
		t.Fatal("missing adoption record or guide link")
	}
	rules, err := initRules(source)
	if err != nil {
		t.Fatal(err)
	}
	original := source[developmentGuide]
	for _, id := range []string{rules[1].Target, "unknown"} {
		source[developmentGuide] = bytes.ReplaceAll(original, []byte(rules[0].Target), []byte(id))
		if _, err := buildInitProject(revision, source); err == nil {
			t.Error("accepted duplicate or unknown use")
		}
	}
	source[developmentGuide] = original
	source[rules[0].Path] = []byte("---\nreferences: [broken]\n---\n")
	if _, err := buildInitProject(revision, source); err == nil {
		t.Error("accepted malformed radix")
	}
}
