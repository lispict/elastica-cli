package main

import (
	"strings"
	"testing"
	"testing/fstest"
)

const themeA = "docs/specs/x/a.md"
const themeB = "docs/specs/y/b.md"
const definitionA = "id: A\nkind: actor\ndomain: demo\ndecision: draft"
const definitionB = "id: B\nkind: item\ndomain: demo\ndecision: draft"

func formattedSpec(title, definition, tail string) string {
	return "## " + title + "\n\n```yaml\n" + definition + "\n```\n\n" + tail + "\n"
}

func markdownFixture() fstest.MapFS {
	f := fixture()
	f[themeA].Data = []byte("# a\n\n[Outside](#missing \"reads:outside\")\n\n" +
		formattedSpec("Actor", definitionA, "[Read](../y/b.md#%E8%A9%B3%E7%B4%B0 \"reads:B\")\n\n[Ordinary link](#missing)\n\n"+
			"```markdown\n## Not a definition\n[Example](#missing \"reads:example\")\n```") +
		"\n## Explanation\n\n[Ignored](#missing \"reads:outside\")\n")
	f[themeB].Data = []byte("# b\n\n" +
		formattedSpec("Item", definitionB, "### 詳細\n\nText.") +
		formattedSpec("Another item", strings.Replace(definitionB, "id: B", "id: C", 1), ""))
	return f
}

func TestThemedMarkdown(t *testing.T) {
	f := markdownFixture()
	g, err := load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Definitions) != 3 || len(g.Edges) != 1 || g.Definitions["A"] != (Location{themeA, 8}) ||
		g.Edges[0] != (Edge{Source: "A", Type: "reads", Target: "B", Location: Location{themeA, 14}, typeLine: 14}) {
		t.Fatalf("wrong detection or source positions: defs=%+v edges=%+v", g.Definitions, g.Edges)
	}
	f[themeA].Data = []byte(strings.ReplaceAll(string(f[themeA].Data), "\n", "\r\n"))
	if _, err := load(f); err != nil {
		t.Fatal(err)
	}
}

func TestThemedDiagnostics(t *testing.T) {
	for _, tc := range []struct{ name, old, replacement, code string }{
		{"E-016 unknown ID", "reads:B", "reads:missing", "UNKNOWN_REFERENCE"},
		{"E-055 wrong target kind", "reads:B", "reads:A", "WRONG_ENDPOINT_KIND"},
		{"wrong fragment", "#%E8%A9%B3%E7%B4%B0", "#another-item", "LINK_TARGET_MISMATCH"},
		{"outside tree", "../y/b.md", "https://example.invalid/b.md", "LINK_TARGET_MISMATCH"},
		{"missing fragment", "#%E8%A9%B3%E7%B4%B0", "", "LINK_TARGET_MISMATCH"},
		{"unknown relation", "reads:B", "notinmodel:B", "UNKNOWN_RELATION"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := markdownFixture()
			f[themeA].Data = []byte(strings.Replace(string(f[themeA].Data), tc.old, tc.replacement, 1))
			d := expect(t, f, tc.code)
			if d.Line != 14 || d.File != themeA || d.Edge == nil || d.Edge.Source != "A" {
				t.Fatalf("wrong source position: %+v", d)
			}
			if tc.code == "WRONG_ENDPOINT_KIND" && (!strings.Contains(d.Message, "expected item") || !strings.Contains(d.Message, "actual actor")) {
				t.Fatalf("expected and actual kinds not shown: %v", d)
			}
		})
	}
}

func TestThemedMalformedDefinitions(t *testing.T) {
	for _, tc := range []struct{ definition, tail, code string }{
		{strings.TrimPrefix(definitionA, "id: A\n"), "", "MISSING_FIELD"},
		{definitionA + "\nkind: item", "", "DUPLICATE_KEY"},
		{definitionA, "```yaml\n" + definitionB + "\n```", "MULTIPLE_SPEC_DEFINITIONS"},
		{definitionA, formattedSpec("Again", definitionA, ""), "DUPLICATE_ID"},
	} {
		f := markdownFixture()
		f[themeA].Data = []byte("# a\n\n" + formattedSpec("Actor", tc.definition, tc.tail))
		expect(t, f, tc.code)
	}
}

func TestThemedAndYAMLRelationships(t *testing.T) {
	f := markdownFixture()
	def := definitionA + "\nrelationships: [{type: reads, target: B}]"
	f[themeA].Data = []byte("# a\n\n" + formattedSpec("A", def, "[Same](../y/b.md#item 'reads:B')"))
	g, err := load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 1 || len(g.warnings) != 1 || g.warnings[0].Code != "DUPLICATE_RELATION" {
		t.Fatalf("relation deduplication: edges=%+v warnings=%+v", g.Edges, g.warnings)
	}
}

func TestThemedTitle(t *testing.T) {
	for _, heading := range []string{"# Renamed", "Intro without a title", "## a"} {
		f := markdownFixture()
		f[themeA].Data = []byte(strings.Replace(string(f[themeA].Data), "# a", heading, 1))
		d := expect(t, f, "INVALID_SPEC_TITLE")
		if d.File != themeA || d.Line != 1 {
			t.Fatal(d)
		}
	}
}
