package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

const extraRecords = `- name: paths
  fields:
  - {name: docs, type: text, optional: true}
  - {name: elastica, type: text, optional: true}
- name: issue
  fields:
  - {name: id, type: text}
  - {name: kind, type: text}
  - {name: status, type: text}
  - {name: priority, type: text, optional: true}
  - {name: targets, type: text, many: true}
  - {name: decisions, type: issue_decision, many: true, optional: true}
  - {name: retirements, type: retirement, many: true, optional: true}
- name: retirement
  fields:
  - {name: id, type: text}
  - {name: retired_at, type: text}
  - {name: reason, type: text}
  - {name: revision, type: text}
  - {name: replaced_by, type: text, many: true}
- name: issue_decision
  fields:
  - {name: key, type: text}
  - {name: targets, type: text, many: true}
  - {name: revision, type: text}
  - {name: scope, type: text}
  - {name: outcome, type: text}
  - {name: reason, type: text}
- name: habitat
  fields:
  - {name: id, type: text}
  - {name: uses, type: text, many: true}
- name: radix_reference
  fields:
  - {name: id, type: text}
  - {name: section, type: text}
  - {name: specs, type: text, many: true}
- name: rule_source
  fields:
  - {name: repository, type: text}
  - {name: revision, type: text}
  - {name: rules, type: inherited_rule, many: true}
- name: inherited_rule
  fields:
  - {name: target, type: text}
  - {name: path, type: text}
  - {name: section, type: text, optional: true}
  - {name: changes, type: local_change, many: true}
- name: local_change
  fields:
  - {name: summary, type: text}
  - {name: reason, type: text}
`

var rev = strings.Repeat("a", 40)

const issueI = "id: I\nkind: change_request\nstatus: discussing\ntargets: [S]\n"
const decisionA = "decisions:\n  - {key: a, targets: [S], scope: scope, reason: why, outcome: deferred, revision: " + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + "}\n"

func md2(front, body string) *fstest.MapFile {
	return &fstest.MapFile{Data: []byte("---\n" + front + "---\n# Trial\n" + body)}
}

func projectFixture() fstest.MapFS {
	model := strings.Replace(schema, "kinds: [", extraRecords+"kinds: [", 1)
	return fstest.MapFS{
		schemaPath: {Data: []byte(model)}, domainPath: {Data: []byte("[demo]")},
		"PROJECT.md":                      md(projectHeader),
		"docs/specs/x/s.md":               spec("id: S", "actor"),
		"docs/issues/I.md":                md2(issueI+decisionA, ""),
		"elastica/radix/development.md":   md2("references:\n  - {id: R, section: issue, specs: [S]}\n", "\n## issue\n"),
		"elastica/habitat/development.md": md2("id: H\nuses: [R]\n", "[issue](../radix/development.md#issue)\n"),
	}
}

func projectCheck(f fstest.MapFS) (*snapshot, error) { return newSnapshot(f, true) }

func wantProject(t *testing.T, f fstest.MapFS, code, file string) *Diagnostic {
	t.Helper()
	s, err := projectCheck(f)
	var d *Diagnostic
	if s != nil || !errors.As(err, &d) || d.Code != code || (file != "" && d.File != file) {
		t.Fatalf("want %s in %q, got %#v", code, file, err)
	}
	return d
}

func baseCounts() counts {
	return counts{specs: 1, issues: 1, decisions: 1, radixReferences: 1, radices: 1, habitats: 1, uses: 1}
}

func mustCheck(t *testing.T, f fstest.MapFS) *snapshot {
	t.Helper()
	s, err := projectCheck(f)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestPathsAndRename(t *testing.T) {
	f := projectFixture()
	if s := mustCheck(t, f); s.counts != baseCounts() {
		t.Fatalf("%+v", s.counts)
	}
	f["docs/specs/x/renamed.md"] = f["docs/specs/x/s.md"]
	delete(f, "docs/specs/x/s.md")
	moved := fstest.MapFS{}
	for name, file := range f {
		switch {
		case strings.HasPrefix(name, "docs/"):
			moved["handbook/"+strings.TrimPrefix(name, "docs/")] = file
		case strings.HasPrefix(name, "elastica/"):
			moved["config/rules/"+strings.TrimPrefix(name, "elastica/")] = file
		default:
			moved[name] = file
		}
	}
	moved["PROJECT.md"] = md(projectHeader + "\npaths: {docs: handbook, elastica: config/rules}")
	moved["handbook/metamodel/model.yaml"] = f[schemaPath]
	if s := mustCheck(t, moved); s.counts != baseCounts() {
		t.Fatalf("%+v", s.counts)
	}
}

func TestInvalidPathsAndNoFallback(t *testing.T) {
	for _, value := range []string{"null", "false", "''", "/tmp", "../docs", "x/../docs", "C:/docs", `'a\b'`} {
		f := projectFixture()
		f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: " + value + "}")
		d := wantProject(t, f, map[bool]string{true: "INVALID_PATH", false: "INVALID_TYPE"}[strings.ContainsAny(value, "/\\")], "PROJECT.md")
		if !strings.Contains(d.Message, "paths.docs") {
			t.Fatal(d)
		}
	}
	f := projectFixture()
	f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: missing}")
	wantProject(t, f, "READ_ERROR", "missing")
	f["PROJECT.md"] = md(projectHeader + "\npaths: {elastica: missing}")
	wantProject(t, f, "READ_ERROR", "missing")
	f["PROJECT.md"] = md(projectHeader + "\npaths: {unknown: x}")
	wantProject(t, f, "UNKNOWN_FIELD", "PROJECT.md")
	f = projectFixture()
	f["docs/file.md"] = md("id: X")
	f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: docs/file.md}")
	wantProject(t, f, "NOT_DIRECTORY", "docs/file.md")
}

func TestOutsideSymlinks(t *testing.T) {
	dir := t.TempDir()
	external := t.TempDir()
	write := func(name, data string) {
		t.Helper()
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, file := range projectFixture() {
		write(name, string(file.Data))
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	try := func(code string) {
		t.Helper()
		_, err := newSnapshot(root.FS(), true)
		var d *Diagnostic
		if !errors.As(err, &d) || d.Code != code {
			t.Fatalf("want %s, got %v", code, err)
		}
	}
	if err := os.Symlink(external, filepath.Join(dir, "outside")); err != nil {
		t.Skip(err)
	}
	write("PROJECT.md", projectHeader+"\npaths: {docs: outside}")
	os.WriteFile(filepath.Join(dir, "PROJECT.md"), md(projectHeader+"\npaths: {docs: outside}").Data, 0o600)
	try("OUTSIDE_PROJECT")
	os.WriteFile(filepath.Join(dir, "PROJECT.md"), md(projectHeader).Data, 0o600)
	// archived file that links out of the project, and a broken link inside it
	year := filepath.Join(dir, "docs/archive/issues/2026")
	os.MkdirAll(year, 0o700)
	os.Symlink(external, filepath.Join(year, "copy.md"))
	try("OUTSIDE_PROJECT")
	os.Remove(filepath.Join(year, "copy.md"))
	os.Symlink("../../../missing", filepath.Join(year, "missing.md"))
	try("READ_ERROR")
	// a retirement ledger that links out of the project
	os.Remove(filepath.Join(year, "missing.md"))
	os.Symlink(filepath.Join(external, "ledger"), filepath.Join(dir, ledgerFile))
	try("OUTSIDE_PROJECT")
}

func TestProjectHeader(t *testing.T) {
	for _, tc := range []struct{ front, code string }{
		{projectHeader + "\nformat_version: '1'", "UNSUPPORTED_VERSION"},
		{projectHeader + "\nformat_version: 2", "UNSUPPORTED_VERSION"},
		{projectHeader + "\ndevelopment: {branches: {main: {}}}", "MISSING_FIELD"},
		{projectHeader + "\ndevelopment: {branches: {main: {role: ''}}}", "INVALID_TYPE"},
		{projectHeader + "\ndevelopment: {branches: []}", "INVALID_TYPE"},
		{projectHeader + "\ndevelopment: {commit_policy: 1}", "INVALID_TYPE"},
		{projectHeader + "\ndevelopment: []", "INVALID_TYPE"},
		{projectHeader + "\nid: Q", "DUPLICATE_KEY"},
		{"id: P\nkind: other\nname: n\nlanguage: ja", "INVALID_PROJECT"},
	} {
		f := projectFixture()
		f["PROJECT.md"] = md(tc.front)
		wantProject(t, f, tc.code, "PROJECT.md")
	}
	f := projectFixture()
	f["PROJECT.md"] = md(projectHeader + "\nformat_version: 1\ndevelopment: {version_control: git, commit_policy: reviewable_units, branches: {main: {role: integration}}}")
	mustCheck(t, f)
}

func TestIssue(t *testing.T) {
	f := projectFixture()
	f["docs/issues/I.md"] = md2("id: S\nkind: k\nstatus: s\ntargets: [S]\n", "")
	d := wantProject(t, f, "DUPLICATE_ID", "docs/issues/I.md")
	if !strings.Contains(d.Message, "docs/specs/x/s.md:2") {
		t.Fatal(d)
	}
	f["docs/issues/I.md"] = md2("id: I\nkind: k\nstatus: s\ntargets: [I]\n", "")
	if d = wantProject(t, f, "UNKNOWN_REFERENCE", "docs/issues/I.md"); d.Line != 5 || !strings.Contains(d.Message, "unknown spec I") {
		t.Fatal(d)
	}
	f["docs/issues/I.md"] = md2(issueI+decisionA+strings.TrimPrefix(decisionA, "decisions:\n"), "")
	wantProject(t, f, "DUPLICATE_DECISION", "docs/issues/I.md")
	f["docs/issues/I.md"] = md2(issueI, "")
	if s := mustCheck(t, f); s.counts.decisions != 0 {
		t.Fatal(s.counts)
	}
	f["docs/issues/I.md"] = md2(issueI+"extra: x\n", "")
	wantProject(t, f, "UNKNOWN_FIELD", "docs/issues/I.md")
}

func TestDecision(t *testing.T) {
	for _, tc := range []struct{ old, new, code string }{
		{"targets: [S], scope", "targets: [], scope", "EMPTY_TARGETS"},
		{"targets: [S], scope", "targets: [other], scope", "OUTSIDE_ISSUE_TARGETS"},
		{"outcome: deferred", "outcome: maybe", "INVALID_OUTCOME"},
		{"revision: " + rev, "revision: abc", "INVALID_REVISION"},
		{"revision: " + rev, "revision: " + strings.ToUpper(rev), "INVALID_REVISION"},
		{"reason: why", "reason: ''", "INVALID_TYPE"},
	} {
		f := projectFixture()
		f["docs/issues/I.md"] = md2(strings.Replace(issueI+decisionA, tc.old, tc.new, 1), "")
		d := wantProject(t, f, tc.code, "docs/issues/I.md")
		if d.Line == 0 {
			t.Fatalf("%s has no line", tc.code)
		}
	}
	// a 64 digit revision is accepted
	f := projectFixture()
	f["docs/issues/I.md"] = md2(strings.Replace(issueI+decisionA, rev, strings.Repeat("b", 64), 1), "")
	mustCheck(t, f)
}

func TestRadixReferences(t *testing.T) {
	f := projectFixture()
	radix := func(front, body string) { f["elastica/radix/development.md"] = md2(front, body) }
	radix("references:\n  - {id: R, section: issue, specs: [missing]}\n", "\n## issue\n")
	wantProject(t, f, "UNKNOWN_REFERENCE", "elastica/radix/development.md")
	radix("references:\n  - {id: R, section: issue, specs: [S]}\n", "\n## review\n")
	wantProject(t, f, "SECTION_MISMATCH", "elastica/radix/development.md")
	radix("references:\n  - {id: R, section: issue, specs: [S]}\n", "\n## issue\n## issue\n")
	wantProject(t, f, "SECTION_MISMATCH", "")
	radix("references:\n  - {id: R, section: issue, specs: [S]}\n  - {id: R2, section: issue, specs: [S]}\n", "\n## issue\n## issue\n")
	wantProject(t, f, "SECTION_MISMATCH", "")
	radix("references:\n  - {id: R, section: issue, specs: []}\n", "\n## issue\n")
	wantProject(t, f, "EMPTY_SPECS", "")
	radix("references: []\n", "\n## issue\n")
	wantProject(t, f, "EMPTY_REFERENCES", "")
	radix("other: 1\n", "")
	wantProject(t, f, "MISSING_FIELD", "")
	radix("references: x\n", "")
	wantProject(t, f, "INVALID_TYPE", "")
	radix("references:\n  - {id: R, section: issue, specs: [S], extra: 1}\n", "\n## issue\n")
	wantProject(t, f, "UNKNOWN_FIELD", "")
	// extra top-level keys and CRLF headings are accepted
	f["elastica/radix/development.md"] = &fstest.MapFile{Data: []byte("---\nnote: x\nreferences:\n  - {id: R, section: issue, specs: [S]}\n---\n\n## issue\r\n")}
	mustCheck(t, f)
	delete(f, "elastica/radix/development.md")
	wantProject(t, f, "READ_ERROR", "elastica/radix")
	f["elastica/radix/README.md"] = md2("", "")
	wantProject(t, f, "NO_INPUTS", "elastica/radix")
}

func TestHabitat(t *testing.T) {
	f := projectFixture()
	habitat := func(front, body string) { f["elastica/habitat/development.md"] = md2(front, body) }
	habitat("id: H\nuses: []\n", "")
	if s := mustCheck(t, f); s.counts.uses != 0 {
		t.Fatal(s.counts)
	}
	habitat("id: H\nuses: [R, R]\n", "")
	wantProject(t, f, "DUPLICATE_USES", "elastica/habitat/development.md")
	habitat("id: H\nuses: [S]\n", "")
	wantProject(t, f, "UNKNOWN_RADIX", "elastica/habitat/development.md")
	habitat("id: R\nuses: []\n", "")
	wantProject(t, f, "DUPLICATE_ID", "elastica/habitat/development.md")
	habitat("id: H\nuses: [R]\n", "[old](../radix/development.md#old)\n")
	wantProject(t, f, "RADIX_LINK_MISMATCH", "elastica/habitat/development.md")
	habitat("id: H\nuses: [R]\n", "[a](../radix/development.md#issue) [b](../radix/development.md#issue) [x](other.md#y)\n")
	mustCheck(t, f)
	habitat("id: H\nuses: [R]\nextra: 1\n", "")
	wantProject(t, f, "UNKNOWN_FIELD", "elastica/habitat/development.md")
}

func TestSharedAndRenamedRadix(t *testing.T) {
	f := projectFixture()
	f["elastica/habitat/other.md"] = md2("id: X\nuses: [R]\n", "")
	f["elastica/radix/new.md"] = f["elastica/radix/development.md"]
	delete(f, "elastica/radix/development.md")
	f["elastica/habitat/development.md"] = md2("id: H\nuses: [R]\n", "[issue](../radix/new.md#issue)\n")
	s := mustCheck(t, f)
	if s.counts.uses != 2 || s.counts.radices != 1 {
		t.Fatal(s.counts)
	}
}

func TestInheritance(t *testing.T) {
	change := "{summary: Keep tasks/, reason: Existing report}"
	rule := func(extra string) string {
		return "{target: R, path: rules.md, section: issue, changes: [" + change + "]" + extra + "}"
	}
	source := func(revision, rules string) string {
		return "inheritance:\n  - repository: source\n    revision: " + revision + "\n    rules: [" + rules + "]\n"
	}
	f := projectFixture()
	f["PROJECT.md"] = md(projectHeader + "\n" + source(rev, rule("")+", {target: H, path: habitat.md, changes: []}"))
	if s := mustCheck(t, f); s.counts.inheritedRules != 2 || s.counts.localChanges != 1 {
		t.Fatal(s.counts)
	}
	for _, tc := range []struct{ source, code string }{
		{source("main", rule("")), "INVALID_REVISION"},
		{source(rev, ""), "EMPTY_RULES"},
		{source(rev, strings.Replace(rule(""), "target: R", "target: I", 1)), "UNKNOWN_RULE"},
		{source(rev, strings.Replace(rule(""), "path: rules.md", "path: ../outside", 1)), "INVALID_PATH"},
		{source(rev, strings.Replace(rule(""), change, "{summary: changed}", 1)), "MISSING_FIELD"},
		{source(rev, strings.Replace(rule(""), "reason: Existing report", "reason: ''", 1)), "INVALID_TYPE"},
		{source(rev, rule("")+", "+rule("")), "DUPLICATE_SOURCE"},
		{source(rev, rule("")) + "  - repository: other\n    revision: " + strings.Repeat("b", 40) + "\n    rules: [{target: R, path: new.md, changes: []}]\n", "DUPLICATE_SOURCE"},
		{"inheritance: x\n", "INVALID_TYPE"},
		{"inheritance: [x]\n", "INVALID_TYPE"},
	} {
		f["PROJECT.md"] = md(projectHeader + "\n" + tc.source)
		wantProject(t, f, tc.code, "PROJECT.md")
	}
}

func lines(rows ...string) []string { return rows }

func TestHistoryAndReview(t *testing.T) {
	f := projectFixture()
	accepted := strings.Replace(issueI+decisionA, "outcome: deferred", "outcome: accepted", 1)
	f["docs/issues/I.md"] = md2(strings.Replace(accepted, "status: discussing", "status: closed", 1), "")
	s := mustCheck(t, f)
	if got := s.history("", false); len(got) != 0 {
		t.Fatal("closed issue listed as open")
	}
	if got := s.history("S", true); len(got) != 1 || got[0].path != "docs/issues/I.md" {
		t.Fatalf("%+v", got)
	}
	if s.history("I", true)[0] != s.history("S", true)[0] {
		t.Fatal("history by issue and by spec differ")
	}
	out, err := s.review("I", "a", rev)
	if err != nil || string(out) != `{"issue":"I","key":"a","revision":"`+rev+`","targets":["S"],"scope":"scope"}`+"\n" {
		t.Fatal(string(out), err)
	}
	for _, tc := range []struct{ id, key, revision, code string }{
		{"I", "a", strings.Repeat("b", 40), "REVISION_MISMATCH"},
		{"I", "missing", rev, "MISSING_DECISION"},
		{"none", "a", rev, "UNKNOWN_ISSUE"},
	} {
		if _, err := s.review(tc.id, tc.key, tc.revision); err == nil || err.(*Diagnostic).Code != tc.code {
			t.Fatalf("%v", tc)
		}
	}
	// a deferred decision is not accepted
	s = mustCheck(t, projectFixture())
	if _, err := s.review("I", "a", rev); err == nil || err.(*Diagnostic).Code != "NOT_ACCEPTED" {
		t.Fatal(err)
	}
}

func TestArchivedIssues(t *testing.T) {
	f := projectFixture()
	accepted := strings.Replace(issueI+decisionA, "outcome: deferred", "outcome: accepted", 1)
	closed := strings.Replace(accepted, "status: discussing", "status: closed", 1)
	delete(f, "docs/issues/I.md")
	f["docs/archive/issues/2026/original.md"] = md2(closed, "")
	s := mustCheck(t, f)
	if s.counts.issues != 1 || len(s.history("", false)) != 0 {
		t.Fatal(s.counts)
	}
	if got := s.history("S", true); len(got) != 1 || got[0].path != "docs/archive/issues/2026/original.md" {
		t.Fatalf("%+v", got)
	}
	if _, err := s.review("I", "a", rev); err != nil {
		t.Fatal(err)
	}
	f["docs/archive/issues/2027/other.md"] = md2(strings.Replace(closed, "id: I", "id: J", 1), "")
	s = mustCheck(t, f)
	if s.counts.issues != 2 || len(s.history("S", true)) != 2 {
		t.Fatal(s.counts)
	}
	// reopening in the active directory keeps the archived one and lists only the open one
	delete(f, "docs/archive/issues/2026/original.md")
	f["docs/issues/I.md"] = md2(accepted, "")
	s = mustCheck(t, f)
	open := s.history("", false)
	if len(open) != 1 || open[0].id != "I" || len(s.history("S", true)) != 2 {
		t.Fatal(open)
	}
	// optional placeholders are accepted; a missing directory is just zero issues
	f["docs/archive/issues/.gitkeep"] = &fstest.MapFile{}
	f["docs/archive/issues/2028/notes.txt"] = &fstest.MapFile{}
	mustCheck(t, f)
	delete(f, "docs/issues/I.md")
	delete(f, "docs/archive/issues/2027/other.md")
	delete(f, "docs/archive/issues/2028/notes.txt")
	delete(f, "docs/archive/issues/.gitkeep")
	delete(f, "docs/archive/issues/2027")
	if s := mustCheck(t, f); s.counts.issues != 0 || s.counts.decisions != 0 {
		t.Fatal(s.counts)
	}
}

func TestArchiveValidation(t *testing.T) {
	f := projectFixture()
	closed := strings.Replace(issueI+decisionA, "status: discussing", "status: closed", 1)
	const copyPath = "docs/archive/issues/2026/copy.md"
	f[copyPath] = md2(closed, "")
	d := wantProject(t, f, "DUPLICATE_ID", copyPath)
	if !strings.Contains(d.Message, "docs/issues/I.md:2") {
		t.Fatal(d)
	}
	f[copyPath] = md2(strings.Replace(issueI, "id: I", "id: J", 1), "")
	wantProject(t, f, "ISSUE_NOT_CLOSED", copyPath)
	f[copyPath] = md2(strings.Replace(strings.Replace(closed, "id: I", "id: J", 1), "targets: [S]\n", "targets: [missing]\n", 1), "")
	wantProject(t, f, "UNKNOWN_REFERENCE", copyPath)
	f[copyPath] = &fstest.MapFile{Data: []byte("broken")}
	wantProject(t, f, "INVALID_FRONT_MATTER", copyPath)
	delete(f, copyPath)
	f["docs/archive/issues/bad/year.md"] = md2(issueI, "")
	wantProject(t, f, "INVALID_ARCHIVE_YEAR", "docs/archive/issues/bad")
	delete(f, "docs/archive/issues/bad/year.md")
	f["docs/archive/issues/2026x"] = &fstest.MapFile{Data: []byte("x")}
	wantProject(t, f, "INVALID_ARCHIVE_YEAR", "docs/archive/issues/2026x")
	delete(f, "docs/archive/issues/2026x")
	f["docs/archive/issues/2026/nested/item.md"] = md2(strings.Replace(closed, "id: I", "id: J", 1), "")
	wantProject(t, f, "NOT_REGULAR_FILE", "docs/archive/issues/2026/nested")
	delete(f, "docs/archive/issues/2026/nested/item.md")
	f["docs/issues/nested/item.md"] = md2(issueI, "")
	wantProject(t, f, "NOT_REGULAR_FILE", "docs/issues/nested")
	// an archive that is a file, and an issues directory that is a file
	f = projectFixture()
	f["docs/archive"] = &fstest.MapFile{Data: []byte("x")}
	wantProject(t, f, "NOT_DIRECTORY", "docs/archive")
	f = projectFixture()
	f["docs/issues"] = &fstest.MapFile{Data: []byte("x")}
	delete(f, "docs/issues/I.md")
	wantProject(t, f, "NOT_DIRECTORY", "docs/issues")
	// a documented limit: only Markdown files are read, other files are ignored
	f = projectFixture()
	f["docs/issues/notes.txt"] = &fstest.MapFile{Data: []byte("x")}
	f["docs/issues/.hidden"] = &fstest.MapFile{Data: []byte("x")}
	mustCheck(t, f)
}

const retiredRecord = "retirements:\n  - {id: old, reason: merged, retired_at: '2026-12-13T00:00:00Z', revision: " + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" + ", replaced_by: [S]}\n"

func TestRetiredIDs(t *testing.T) {
	f := projectFixture()
	withRetired := func(extra string) {
		f["docs/issues/I.md"] = md2(strings.Replace(issueI, "[S]", "[S, old]", 1)+decisionA+extra, "")
	}
	withRetired(retiredRecord)
	wantProject(t, f, "UNKNOWN_REFERENCE", "docs/issues/I.md")
	f[ledgerFile] = &fstest.MapFile{Data: []byte("old\n")}
	s := mustCheck(t, f)
	if got := s.history("old", true); len(got) != 1 {
		t.Fatal(got)
	}
	if len(s.graph.Definitions) != 1 {
		t.Fatal("a retired ID must not count as a current spec")
	}
	// the ledger names an ID that the issue targets, but no record exists
	withRetired("")
	d := wantProject(t, f, "MISSING_RETIREMENT", "docs/issues/I.md")
	if !strings.Contains(d.Message, "old") {
		t.Fatal(d)
	}
	// each defect of a retirement record
	for _, tc := range []struct{ old, new, code string }{
		{"replaced_by: [S]", "replaced_by: [missing]", "UNKNOWN_REFERENCE"},
		{"replaced_by: [S]", "replaced_by: [old]", "INVALID_REPLACEMENT"},
		{"replaced_by: [S]", "replaced_by: [S, S]", "INVALID_REPLACEMENT"},
		{"2026-12-13T00:00:00Z", "2026-02-30T00:00:00Z", "INVALID_RETIRED_AT"},
		{"2026-12-13T00:00:00Z", "2026-12-13T00:00:00+09:00", "INVALID_RETIRED_AT"},
		{"2026-12-13T00:00:00Z", "2026-12-13 00:00:00Z", "INVALID_RETIRED_AT"},
		{"2026-12-13T00:00:00Z", "2026-12-13T24:00:00Z", "INVALID_RETIRED_AT"},
		{"2026-12-13T00:00:00Z", "2026-12-13T00:00:00.5Z", "INVALID_RETIRED_AT"},
		{"revision: " + rev, "revision: main", "INVALID_REVISION"},
		{"reason: merged", "reason: ''", "INVALID_TYPE"},
		{"{id: old,", "{id: other,", "MISSING_LEDGER_ENTRY"},
	} {
		withRetired(strings.Replace(retiredRecord, tc.old, tc.new, 1))
		wantProject(t, f, tc.code, "docs/issues/I.md")
	}
	// the record must belong to an issue that targets the ID
	withRetired(retiredRecord)
	f["docs/issues/J.md"] = md2("id: J\nkind: k\nstatus: open\ntargets: [S]\n"+retiredRecord, "")
	wantProject(t, f, "MISSING_ISSUE_TARGET", "docs/issues/J.md")
	f["docs/issues/J.md"] = md2("id: J\nkind: k\nstatus: open\ntargets: [S, old]\n"+retiredRecord, "")
	wantProject(t, f, "DUPLICATE_RETIREMENT", "docs/issues/J.md")
	// a replacement that is itself retired without a record
	delete(f, "docs/issues/J.md")
	withRetired(strings.Replace(retiredRecord, "replaced_by: [S]", "replaced_by: [gone]", 1))
	f[ledgerFile] = &fstest.MapFile{Data: []byte("old\ngone\n")}
	wantProject(t, f, "RETIRED_REFERENCE", "docs/issues/I.md")
}

func TestRetiredIDReuseAndReferences(t *testing.T) {
	for _, tc := range []struct {
		ledger, file string
		edit         func(fstest.MapFS)
	}{
		{"S\n", "docs/specs/x/s.md", nil},
		{"I\n", "docs/issues/I.md", nil},
		{"H\n", "elastica/habitat/development.md", nil},
		{"R\n", "elastica/radix/development.md", nil},
		{"P\n", "PROJECT.md", nil},
		{"demo\n", "docs/metamodel/domains.yaml", nil},
	} {
		f := projectFixture()
		f[ledgerFile] = &fstest.MapFile{Data: []byte(tc.ledger)}
		wantProject(t, f, "RETIRED_ID_REUSE", tc.file)
	}
	f := projectFixture()
	f[ledgerFile] = &fstest.MapFile{Data: []byte("old\n")}
	f["docs/specs/x/s.md"] = spec("id: S\nrelationships:\n  - {type: reads, target: old}\n  - {type: reads, target: missing}", "actor")
	f["docs/specs/y/b.md"] = spec("id: B", "item")
	d := wantProject(t, f, "RETIRED_REFERENCE", "docs/specs/x/s.md")
	if len(d.Additional) != 1 || d.Additional[0].Code != "UNKNOWN_REFERENCE" {
		t.Fatalf("%+v", d)
	}
	// a retired ID in a radix reference is rejected too
	f = projectFixture()
	f[ledgerFile] = &fstest.MapFile{Data: []byte("old\n")}
	f["elastica/radix/development.md"] = md2("references:\n  - {id: R, section: issue, specs: [old]}\n", "\n## issue\n")
	wantProject(t, f, "RETIRED_REFERENCE", "elastica/radix/development.md")
}

func TestLedgerFormat(t *testing.T) {
	for _, data := range []string{"old\n\n", " old\n", "old \n", "old\nold\n", "\n", "a\n\tb\n"} {
		f := projectFixture()
		f[ledgerFile] = &fstest.MapFile{Data: []byte(data)}
		wantProject(t, f, "INVALID_RETIRED_LEDGER", ledgerFile)
	}
	for _, data := range []string{"", "old", "old\r\nolder\r\n", "old\nolder\n"} {
		f := projectFixture()
		f[ledgerFile] = &fstest.MapFile{Data: []byte(data)}
		mustCheck(t, f)
	}
	f := projectFixture()
	f[ledgerFile] = &fstest.MapFile{Data: []byte("a\nb\n\nc\n")}
	if d := wantProject(t, f, "INVALID_RETIRED_LEDGER", ledgerFile); d.Line != 3 {
		t.Fatal(d)
	}
	f[ledgerFile] = &fstest.MapFile{Mode: os.ModeDir}
	wantProject(t, f, "READ_ERROR", ledgerFile)
}

func TestDomainIDs(t *testing.T) {
	f := projectFixture()
	f[domainPath].Data = []byte("[demo, S]")
	d := wantProject(t, f, "DUPLICATE_ID", "docs/specs/x/s.md")
	if !strings.Contains(d.Message, "domains.yaml") {
		t.Fatal(d)
	}
}

func TestIssueListIsKeptInFileOrder(t *testing.T) {
	f := projectFixture()
	other := strings.Replace(issueI, "id: I", "id: A", 1)
	f["docs/issues/A.md"] = md2(other, "")
	f["docs/archive/issues/2025/z.md"] = md2(strings.Replace(strings.Replace(issueI, "id: I", "id: Z", 1), "discussing", "closed", 1), "")
	s := mustCheck(t, f)
	var ids []string
	for _, row := range s.history("S", true) {
		ids = append(ids, row.id)
	}
	if strings.Join(ids, ",") != "A,I,Z" {
		t.Fatal(ids)
	}
}

func TestOutputIsRubyCompatible(t *testing.T) {
	f := projectFixture()
	f["docs/issues/I.md"] = md2("id: I\nkind: change_request\nstatus: discussing\ntargets: [S]\n"+
		"decisions:\n  - {key: a, targets: [S], scope: \"<a & b> \\\"q\\\" \\\\ é 日本語 \\t \\u001f \\u2028 /\", reason: why, outcome: deferred, revision: "+rev+"}\n", "")
	s := mustCheck(t, f)
	got := string(issuesJSON(s.history("S", true)))
	want := `[{"id":"I","kind":"change_request","status":"discussing","targets":["S"],"decisions":[{"key":"a","targets":["S"],"scope":"<a & b> \"q\" \\ é 日本語 \t \u001f ` + "\u2028" + ` /","reason":"why","outcome":"deferred","revision":"` + rev + `"}],"path":"docs/issues/I.md"}]` + "\n"
	if got != want {
		t.Fatalf("\n got %s\nwant %s", got, want)
	}
	if string(s.countsJSON()) != `{"specs":1,"relations":0,"issues":1,"decisions":1,"radix_references":1,"radices":1,"habitats":1,"uses":1,"inherited_rules":0,"local_changes":0}`+"\n" {
		t.Fatal(string(s.countsJSON()))
	}
}

func TestModelMustDeclareProjectRecords(t *testing.T) {
	f := projectFixture()
	f[schemaPath].Data = []byte(schema)
	wantProject(t, f, "INVALID_MODEL", "")
	f = projectFixture()
	f[schemaPath].Data = []byte(strings.Replace(string(f[schemaPath].Data), "{name: targets, type: text, many: true}\n  - {name: decisions", "{name: targets, type: text}\n  - {name: decisions", 1))
	wantProject(t, f, "INVALID_MODEL", "")
}

func TestRequiredReaderFieldsCannotBecomeOptional(t *testing.T) {
	for _, field := range []string{"status", "scope", "uses", "section", "rules", "changes"} {
		t.Run(field, func(t *testing.T) {
			f := projectFixture()
			f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: handbook}")
			for name, entry := range f {
				if strings.HasPrefix(name, "docs/") {
					f["handbook/"+strings.TrimPrefix(name, "docs/")] = entry
					delete(f, name)
				}
			}
			const file = "handbook/metamodel/model.yaml"
			f[file].Data = []byte(strings.Replace(string(f[file].Data), "name: "+field+", type:", "name: "+field+", optional: true, type:", 1))
			f["handbook/issues/I.md"] = md2(strings.Replace(issueI, "status: discussing\n", "", 1), "")
			d := wantProject(t, f, "INVALID_MODEL", file)
			if !strings.Contains(d.Message, "field "+field+" ") {
				t.Fatal(d)
			}
		})
	}
}

func TestIssueBooleanJSON(t *testing.T) {
	f := projectFixture()
	f[schemaPath].Data = []byte(strings.Replace(string(f[schemaPath].Data), "  - {name: priority,", "  - {name: flag, type: boolean, optional: true}\n  - {name: priority,", 1))
	for _, literal := range []string{"True", "FALSE"} {
		f["docs/issues/I.md"] = md2(issueI+"flag: "+literal+"\n", "")
		s := mustCheck(t, f)
		for _, rows := range [][]*issue{s.history("", false), s.history("S", true)} {
			raw := issuesJSON(rows)
			if !json.Valid(raw) || !strings.Contains(string(raw), `"flag":`+strings.ToLower(literal)) {
				t.Fatal(string(raw))
			}
		}
	}
}
