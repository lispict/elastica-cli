package main

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func md(front string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\n" + front + "\n---\n# Example\n")}
}

const projectHeader = "id: P\nkind: project\nname: trial\nlanguage: ja"

func fixture() fstest.MapFS {
	return fstest.MapFS{
		schemaPath: {Data: []byte(schema)}, domainPath: {Data: []byte("[demo]")},
		"PROJECT.md":        md(projectHeader),
		"docs/specs/x/a.md": spec("id: A\nrelationships:\n  - type: reads\n    target: B", "actor"),
		"docs/specs/y/b.md": spec("id: B", "item"),
	}
}

func TestForwardAndCustomPath(t *testing.T) {
	f := fixture()
	f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: handbook}\nformat_version: 1")
	for _, name := range []string{"metamodel/model.yaml", "metamodel/domains.yaml", "specs/x/a.md", "specs/y/b.md"} {
		f["handbook/"+name] = f["docs/"+name]
		delete(f, "docs/"+name)
	}
	f["handbook/specs/y/b.md"].Data = []byte("---\r\nid: B\r\nkind: item\r\ndomain: demo\r\ndecision: draft\r\n---\r\n# B\r\n---\r\n")
	g, err := load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Definitions) != 2 || len(g.Edges) != 1 || g.Definitions["B"] != (Location{"handbook/specs/y/b.md", 2}) ||
		g.Edges[0] != (Edge{Source: "A", Type: "reads", Target: "B", Location: Location{"handbook/specs/x/a.md", 5}, typeLine: 4}) {
		t.Fatalf("unexpected graph: %+v", g)
	}
}

func TestQuotedID(t *testing.T) {
	f := fixture()
	f["docs/specs/x/a.md"] = spec("id: A\nrelationships: [{type: reads, target: 'yes'}]", "actor")
	f["docs/specs/y/b.md"] = spec("id: 'yes'", "item")
	if _, err := load(f); err != nil {
		t.Fatal(err)
	}
}

func TestDiagnostics(t *testing.T) {
	const a = "docs/specs/x/a.md"
	const b = "docs/specs/y/b.md"
	for _, tc := range []struct {
		file, front, code string
		line              int
		contains          string
	}{
		{a, "id: P", "DUPLICATE_ID", 2, "PROJECT.md:2"},
		{b, "id: A", "DUPLICATE_ID", 2, a + ":2"},
		{a, "id: A\nrelationships: [{type: reads, target: C}]", "UNKNOWN_REFERENCE", 3, "A reads C"},
		{a, "id: A\nid: B", "DUPLICATE_KEY", 3, "line 2"},
		{a, "id: A\nrelationships: [{type: reads, target: B, target: A}]", "DUPLICATE_KEY", 3, "target"},
		{a, "id: yes", "INVALID_TYPE", 2, "quote"},
		{a, "id: 123", "INVALID_TYPE", 2, "id"},
		{a, "id: true", "INVALID_TYPE", 2, "id"},
		{a, "id: A\nrelationships: [{type: reads, target: null}]", "INVALID_TYPE", 3, "target"},
		{a, "id: A\nrelationships: {}", "INVALID_TYPE", 3, "list"},
		{a, "id: A\nrelationships: [false]", "INVALID_TYPE", 3, "mapping"},
		{a, "id: A\nrelationships: [{type: reads}]", "MISSING_FIELD", 3, "target"},
		{a, "id: [", "INVALID_YAML", 0, "yaml"},
		{"PROJECT.md", "format_version: 2", "UNSUPPORTED_VERSION", 2, "format_version"},
		{"PROJECT.md", "format_version: '1'", "UNSUPPORTED_VERSION", 2, "format_version"},
		{"PROJECT.md", projectHeader + "\npaths: {docs: ../escape}", "INVALID_PATH", 6, "paths.docs"},
		{"PROJECT.md", projectHeader + "\npaths: {docs: null}", "INVALID_TYPE", 6, "paths.docs"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f := fixture()
			if tc.file == "PROJECT.md" {
				f[tc.file] = md(tc.front)
			} else {
				f[tc.file] = spec(tc.front, "actor")
			}
			g, err := load(f)
			var d *Diagnostic
			if g != nil || !errors.As(err, &d) || d.Code != tc.code || d.File != tc.file || d.Line != tc.line || !strings.Contains(d.Message, tc.contains) {
				t.Fatalf("graph=%v diagnostic=%#v", g, err)
			}
		})
	}
}

func TestNoInputs(t *testing.T) {
	f := fixture()
	f["docs/specs/x/a.md"].Data = []byte("# No YAML")
	if _, err := load(f); err == nil {
		t.Fatal("missing front matter accepted")
	}
	delete(f, "docs/specs/x/a.md")
	delete(f, "docs/specs/y/b.md")
	f["docs/specs/README.md"] = md("id: X")
	if _, err := load(f); err == nil {
		t.Fatal("empty input accepted")
	}
}

func TestOutsideProject(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "PROJECT.md"), md(projectHeader).Data, 0600); err != nil {
		t.Fatal(err)
	}
	external := t.TempDir()
	if err := os.MkdirAll(filepath.Join(external, "specs", "x"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(external, "specs", "x", "a.md"), spec("id: A", "actor").Data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(external, filepath.Join(dir, "docs")); err != nil {
		t.Skip(err)
	}
	if err := check(dir, false, io.Discard); err == nil || !strings.Contains(err.Error(), "escapes") {
		t.Fatal("external symlink accepted")
	}
}
