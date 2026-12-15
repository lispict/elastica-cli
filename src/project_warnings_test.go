package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestProjectDuplicateWarnings(t *testing.T) {
	f := projectFixture()
	f["docs/specs/x/b.md"] = spec("id: B", "item")
	const rel = "\n  - {type: reads, target: B}"
	f["docs/specs/x/s.md"] = spec("id: S\nrelationships:"+rel, "actor")
	clear := mustCheck(t, f)
	counts, err := runProject(f, "check", nil)
	if err != nil || !bytes.Equal(counts, clear.countsJSON()) {
		t.Fatalf("no duplicates: %s, %v", counts, err)
	}

	f["docs/specs/x/s.md"] = spec("id: S\nrelationships:"+strings.Repeat(rel, 3), "actor")
	dup := mustCheck(t, f)
	got, err := runProject(f, "check", nil)
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Relations int
		Warnings  []*Diagnostic
	}
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(dup.graph.warnings)
	if err != nil {
		t.Fatal(err)
	}
	actual, err := json.Marshal(result.Warnings)
	if err != nil || result.Relations != 1 || len(result.Warnings) != 2 ||
		result.Warnings[0].Code != "DUPLICATE_RELATION" || !bytes.Equal(actual, want) ||
		result.Warnings[0].Line >= result.Warnings[1].Line {
		t.Fatalf("duplicate result: %s; warnings expected %s; error %v", got, want, err)
	}
	for _, mode := range []string{"issues", "history"} {
		args := []string{"S"}
		got, err := runProject(f, mode, args)
		if err != nil || !bytes.Equal(got, issuesJSON(clear.history(map[string]string{"history": "S"}[mode], mode == "history"))) {
			t.Fatalf("%s changed: %s; %v", mode, got, err)
		}
	}
}
