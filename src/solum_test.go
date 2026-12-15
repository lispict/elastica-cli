package main

import (
	"strings"
	"testing"
	"testing/fstest"
)

const solumEntry = "elastica/solum/demo/README.md"
const radixMapping = "docs/metamodel/radix-specs.yaml"

func solumFixture() fstest.MapFS {
	f := projectFixture()
	m := strings.Replace(string(f[schemaPath].Data), "name: habitat", "name: solum", 1)
	f[schemaPath].Data = []byte(strings.Replace(m, "name: specs, type: text, many: true", "name: specs, type: text, many: true, optional: true", 1))
	delete(f, "elastica/habitat/development.md")
	f[solumEntry] = md2("id: C\nuses: [R,L]\n", "[shared](../../radix/development.md#issue) [local](radix/foo.md#foo)")
	f["elastica/solum/demo/radix/foo.md"] = md2("references: [{id: L, section: foo}]\n", "## foo\n")
	f["elastica/solum/notes/README.md"] = md2("id: N\nuses: []\n", "")
	return f
}

func TestSolumRulesAndMapping(t *testing.T) {
	f := solumFixture()
	if s := mustCheck(t, f); s.counts.radixReferences != 1 || !strings.Contains(string(s.countsJSON()), `"solums":2`) {
		t.Fatal(string(s.countsJSON()))
	}
	f[radixMapping] = &fstest.MapFile{Data: []byte("L: [S]\n")}
	if s := mustCheck(t, f); s.counts.radixReferences != 2 || s.counts.uses != 2 {
		t.Fatal(s.counts)
	}
	f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: handbook, elastica: config/rules}")
	moved := fstest.MapFS{}
	for k, v := range f {
		k = strings.Replace(k, "docs/", "handbook/", 1)
		moved[strings.Replace(k, "elastica/", "config/rules/", 1)] = v
	}
	if s := mustCheck(t, moved); s.counts.radixReferences != 2 {
		t.Fatal(s.counts)
	}
}

func TestSolumInvalidMapping(t *testing.T) {
	for value, code := range map[string]string{
		"L: []": "EMPTY_SPECS", "L: [X]": "UNKNOWN_REFERENCE", "X: [S]": "UNKNOWN_RADIX",
		"R: [S]": "DUPLICATE_RADIX_SPECS", "L: S": "INVALID_TYPE", "L: [S]\nL: [S]": "DUPLICATE_KEY",
	} {
		f := solumFixture()
		f[radixMapping] = &fstest.MapFile{Data: []byte(value)}
		wantProject(t, f, code, radixMapping)
	}
}

func TestSolumEntryValidation(t *testing.T) {
	f := solumFixture()
	f[solumEntry] = md2("id: C\nuses: [R,L]\n", "[shared](../../radix/development.md#issue) [local](radix/foo.md#wrong)")
	wantProject(t, f, "RADIX_LINK_MISMATCH", solumEntry)
	f[solumEntry] = md2("id: C\nuses: [R,R]\n", "")
	wantProject(t, f, "DUPLICATE_USES", solumEntry)
	f[solumEntry] = md2("id: C\nuses: [X]\n", "")
	wantProject(t, f, "UNKNOWN_RADIX", solumEntry)
	f[solumEntry] = md2("id: S\nuses: []\n", "")
	wantProject(t, f, "DUPLICATE_ID", solumEntry)
}

func TestSolumDecisionBase(t *testing.T) {
	f := solumFixture()
	f[schemaPath].Data = []byte(strings.Replace(string(f[schemaPath].Data), "  - {name: scope, type: text}", "  - {name: base, type: text, optional: true}\n  - {name: scope, type: text}", 1))
	const file = "docs/issues/I.md"
	f[file] = md2(issueI+strings.Replace(decisionA, "scope: scope", "scope: scope, base: "+strings.Repeat("b", 40), 1), "")
	mustCheck(t, f)
	f[file] = md2(issueI+strings.Replace(decisionA, "scope: scope", "scope: scope, base: short", 1), "")
	wantProject(t, f, "INVALID_REVISION", file)
}
