package main

import (
	"encoding/json"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"
)

const activePath = "docs/issues/I.md"
const plannedPath = "docs/archive/issues/2026/I.md"

func closedFixture(body string) fstest.MapFS {
	f := projectFixture()
	f[activePath] = md2(strings.Replace(issueI, "discussing", "closed", 1)+decisionA, body)
	return f
}

func simulate(f fstest.MapFS) preview {
	return plan("I", 2026, func() (fstest.MapFS, error) { return f, nil }, func(string) error { return nil }, nil)
}

func TestArchiveLinks(t *testing.T) {
	f := closedFixture("[仕様](../specs/x/s.md) [規約](../../elastica/radix/development.md#issue) [自分](#trial) [一覧](../specs/)\n")
	f["README.md"] = &fstest.MapFile{Data: []byte("参照 [a](docs/issues/I.md#trial) [a](docs/issues/I.md#trial)\n`[例](missing)` [外部](https://example.org)\n~~~\n[例](missing)\n~~~\n")}
	p := simulate(f)
	if p.Result != "planned" || *p.To != plannedPath || len(p.Changes) != 5 || !reflect.DeepEqual(p, simulate(f)) {
		t.Fatal(p.display())
	}
	for _, v := range p.Checks {
		if v != "passed" {
			t.Fatal(p)
		}
	}
	for i, want := range []string{plannedPath + "#trial", plannedPath + "#trial", "../../../specs/x/s.md", "../../../../elastica/radix/development.md#issue", "../../../specs/"} {
		c := p.Changes[i]
		if c.After != want || !strings.Contains(p.display(), "+ "+want+"\n") {
			t.Fatal(p.display())
		}
		if id := []string{"I", "I", "S", "R", ""}[i]; id == "" && c.TargetID != nil || id != "" && (c.TargetID == nil || *c.TargetID != id) {
			t.Fatal(c)
		}
	}
	if p.Changes[0].Column != 8 || p.Changes[1].Column != 36 {
		t.Fatal(p.display())
	}
}

func TestArchiveThemedTarget(t *testing.T) {
	f := closedFixture("[One](../specs/x/s.md#one) [Two](../specs/x/s.md#two) [File](../specs/x/s.md)")
	section := "id: S\nkind: item\ndomain: demo\ndecision: draft"
	f["docs/specs/x/s.md"].Data = []byte("# s\n\n" + formattedSpec("One", section, "") +
		formattedSpec("Two", strings.Replace(section, "id: S", "id: S2", 1), ""))
	p := simulate(f)
	if p.Result != "planned" || len(p.Changes) != 3 || !reflect.DeepEqual(p, simulate(f)) {
		t.Fatal(p.display())
	}
	for i, want := range []string{"S", "S2", ""} {
		id := p.Changes[i].TargetID
		if want == "" && id != nil || want != "" && (id == nil || *id != want) {
			t.Fatal(p.display())
		}
	}
}

func TestArchiveWarnsForAnExistingHistoricalIncomingLink(t *testing.T) {
	const historical = "docs/archive/notes/2026/old.md"
	f := closedFixture("[live target](../specs/x/s.md)")
	const before = "[old relative path](../../../removed.md#section)\n\n[old issue link](../../../issues/I.md#trial)\n"
	f[historical] = &fstest.MapFile{Data: []byte(before)}
	f["docs/guide.md"] = &fstest.MapFile{Data: []byte("[live incoming](issues/I.md#trial)")}
	p := simulate(f)
	if p.Result != "planned" || len(p.Diagnostics) != 0 || len(p.Warnings) != 1 || len(p.Changes) != 2 ||
		p.Changes[0].Source != "docs/guide.md" || p.Changes[1].Source != activePath ||
		!reflect.DeepEqual(p, simulate(f)) || string(f[historical].Data) != before {
		t.Fatal(p.display())
	}
	want := archiveWarning{"ARCHIVE_LINK_CHANGE", position{Location{historical, 3}, 18}, "I", plannedPath}
	if p.Warnings[0] != want || !strings.Contains(p.display(), historical+":3:18 → I ("+plannedPath+")") {
		t.Fatalf("unexpected warning: %+v\n%s", p.Warnings, p.display())
	}
	encoded, err := json.Marshal(p)
	if err != nil || !strings.Contains(string(encoded), `"warnings":[{"code":"ARCHIVE_LINK_CHANGE","location":{"file":"`+historical+`","line":3,"column":18},"target_id":"I","target_path":"`+plannedPath+`"}]`) {
		t.Fatalf("wrong JSON warning: %s, %v", encoded, err)
	}
	f[historical].Data = []byte("[old relative path](../../../removed.md#section)")
	p = simulate(f)
	encoded, err = json.Marshal(p)
	if err != nil || p.Result != "planned" || strings.Contains(string(encoded), `"warnings"`) {
		t.Fatalf("empty warnings must preserve previous JSON: %s, %v", encoded, err)
	}
}

func TestArchiveKeepsStrictForUncertainHistoricalReferences(t *testing.T) {
	const historical = "docs/archive/notes/2026/old.md"
	f := closedFixture("[live target](../specs/x/s.md)")
	for _, tc := range []struct{ body, code string }{
		{"[typed link](../../../issues/I.md 'reads:I')", "ARCHIVE_LINK_CHANGE"},
		{"![image](../../../issues/I.md)", "ARCHIVE_LINK_CHANGE"},
		{"[reference]: ../../../issues/I.md", "ARCHIVE_LINK_CHANGE"},
		{"[ambiguous URL](../../../bad%xx.md)", "UNRESOLVED_LINK"},
		{"[moving issue bad anchor](../../../issues/I.md#missing)", "UNRESOLVED_LINK"},
		{"[uncertain destination](../../issues/2026/I.md)", "UNRESOLVED_LINK"},
	} {
		f[historical] = &fstest.MapFile{Data: []byte(tc.body)}
		p := simulate(f)
		if p.Result != "blocked" || len(p.Warnings) != 0 || len(p.Changes) != 0 || p.Diagnostics[0].Code != tc.code ||
			p.Diagnostics[0].Locations[0].File != historical {
			t.Fatal(p.display())
		}
	}
	delete(f, historical)
	f["docs/guide.md"] = &fstest.MapFile{Data: []byte("[broken live link](issues/I.md#missing)")}
	p := simulate(f)
	if p.Result != "blocked" || p.Diagnostics[0].Code != "UNRESOLVED_LINK" {
		t.Fatal(p.display())
	}
}

func TestArchiveIgnoresUnrelatedSiblingProjectLink(t *testing.T) {
	f := closedFixture("")
	f["docs/live.md"] = &fstest.MapFile{Data: []byte("[guide](../../sibling/README.md#overview)")}
	p := simulate(f)
	if p.Result != "planned" || len(p.Changes) != 0 {
		t.Fatal(p.display())
	}
	f = closedFixture("[guide](../../../sibling/README.md#overview)")
	p = simulate(f)
	if p.Result != "blocked" || p.Diagnostics[0].Code != "UNRESOLVED_LINK" {
		t.Fatal(p.display())
	}
}

func TestArchivePaths(t *testing.T) {
	f := closedFixture("")
	for name, file := range maps.Clone(f) {
		if strings.HasPrefix(name, "docs/") {
			f["handbook/"+name[5:]] = file
			delete(f, name)
		}
	}
	f["PROJECT.md"] = md(projectHeader + "\npaths: {docs: handbook}")
	p := simulate(f)
	if p.Result != "planned" || len(p.Changes) != 0 || *p.To != "handbook/archive/issues/2026/I.md" {
		t.Fatal(p.display())
	}
	old := "handbook/archive/issues/2025/I.md"
	f[old] = f[*p.From]
	delete(f, *p.From)
	p = simulate(f)
	if p.Result != "already_archived" || *p.To != old || *p.From != old || p.Checks["links"] != "not_run" || p.Checks["history"] != "not_run" {
		t.Fatal(p.display())
	}
}

func TestArchiveBlocked(t *testing.T) {
	for _, tc := range []struct{ body, code string }{
		{"[unused]: ../specs/x/s.md", "UNSUPPORTED_LINK"}, {"[x](missing)", "UNRESOLVED_LINK"}, {"[x](#missing)", "UNRESOLVED_LINK"}, {"## Trial\n[x](#trial)", "UNRESOLVED_LINK"},
		{"![x](../specs/x/s.md)", "UNSUPPORTED_LINK"}, {"[x][a]\n\n[a]: ../specs/x/s.md", "UNSUPPORTED_LINK"},
		{"<a href=\"../specs/x/s.md\">x</a>", "UNRESOLVED_LINK"},
	} {
		f := closedFixture("[valid](../specs/x/s.md)\n\n" + tc.body)
		p := simulate(f)
		if p.Result != "blocked" || len(p.Changes) != 0 || p.Diagnostics[0].Code != tc.code || p.Diagnostics[0].Locations[0].Column < 1 {
			t.Fatal(p.display())
		}
	}
	if p := simulate(projectFixture()); p.Diagnostics[0].Code != "ISSUE_NOT_CLOSED" {
		t.Fatal(p)
	}
	f := closedFixture("")
	f[plannedPath] = f[activePath]
	if p := simulate(f); p.Diagnostics[0].Code != "DUPLICATE_ID" || len(p.Diagnostics[0].Locations) != 2 {
		t.Fatal(p)
	}
	f[plannedPath] = md2(strings.ReplaceAll(strings.Replace(issueI, "discussing", "closed", 1), "id: I", "id: B"), "")
	if p := simulate(f); p.Diagnostics[0].Code != "DESTINATION_EXISTS" {
		t.Fatal(p)
	}
	delete(f, plannedPath)
	n := 0
	p := plan("I", 2026, func() (fstest.MapFS, error) {
		n++
		g := maps.Clone(f)
		if n == 2 {
			g[activePath] = md2(string(f[activePath].Data), "Changed after the initial read.")
		}
		return g, nil
	}, func(string) error { return nil }, nil)
	if p.Diagnostics[0].Code != "INPUT_CHANGED" || len(p.Changes) > 0 {
		t.Fatal(p)
	}
}

func TestArchiveReadOnly(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	git := func(args ...string) {
		t.Helper()
		if out, e := exec.Command("git", args...).CombinedOutput(); e != nil {
			t.Fatal(string(out), e)
		}
	}
	git("init", "-q")
	write := func(name string, data []byte) {
		t.Helper()
		if e := os.MkdirAll(filepath.Dir(name), 0755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(name, data, 0644); e != nil {
			t.Fatal(e)
		}
	}
	for name, file := range projectFixture() {
		write(name, file.Data)
	}
	write(".gitignore", []byte("ignored.md\ndocs/archive/\n"))
	git("add", ".")
	git("-c", "maintenance.auto=false", "-c", "gc.auto=0", "-c", "user.name=trial", "-c", "user.email=test@example.org", "-c", "commit.gpgsign=false", "commit", "-qm", "fixture")
	write(activePath, closedFixture("")[activePath].Data)
	write("new.md", []byte("[x](docs/issues/I.md)"))
	write("ignored.md", []byte("[x](docs/issues/I.md)"))
	capture := func() map[string]string {
		all := map[string]string{}
		err := fs.WalkDir(os.DirFS("."), ".", func(name string, d fs.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() {
				all[name] = "directory"
				return nil
			}
			data, e := os.ReadFile(name)
			all[name] = string(data)
			return e
		})
		if err != nil {
			t.Fatal(err)
		}
		return all
	}
	check := func(result, want string, changes int) {
		t.Helper()
		before := capture()
		p := plan("I", 2026, worktree, vacant, verifyProject)
		if result == "planned" && (len(p.Changes) != 1 || p.Changes[0].Source != "new.md") {
			t.Fatal(p.display())
		}
		if want == "" && (p.Result != result || len(p.Changes) != changes) ||
			want != "" && (p.Result != result || len(p.Changes) != changes || len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != want) {
			t.Fatal(p.display())
		}
		if !maps.Equal(before, capture()) {
			t.Fatal("worktree or git changed")
		}
	}
	check("blocked", "DESTINATION_IGNORED", 0)
	write(plannedPath, []byte("occupied"))
	check("blocked", "DESTINATION_EXISTS", 0)
	git("add", "-f", "--", plannedPath)
	if err := os.Remove(plannedPath); err != nil {
		t.Fatal(err)
	}
	check("blocked", "DESTINATION_EXISTS", 0)
	git("update-index", "--force-remove", "--", plannedPath)
	write(".gitignore", []byte("ignored.md\n"))
	check("planned", "", 1)
	write(".gitignore", []byte("ignored.md\ndocs/archive/issues/*/*.md\n!"+plannedPath+"\n"))
	check("planned", "", 1)
	write(".gitignore", []byte("ignored.md\n"))
	old := filepath.Join("docs", "archive", "issues", "2025", "I.md")
	if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(activePath, old); err != nil {
		t.Fatal(err)
	}
	check("already_archived", "", 0)
	t.Setenv("PATH", t.TempDir())
	if err := vacant(plannedPath); err == nil {
		t.Fatal("missing Git must fail")
	}
}

func TestArchiveIgnoredDefinition(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := exec.Command("git", "init", "-q").Run(); err != nil {
		t.Fatal(err)
	}
	f := closedFixture("[spec](../specs/x/s.md)")
	const hidden = "docs/issues/hidden.md"
	f[".gitignore"] = &fstest.MapFile{Data: []byte(hidden + "\n")}
	for name, file := range f {
		if err := os.MkdirAll(filepath.Dir(name), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, file.Data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ id, code string }{{"I", "DUPLICATE_ID"}, {"other", "INPUT_SCOPE_MISMATCH"}} {
		if err := os.WriteFile(hidden, md2(strings.Replace(issueI, "id: I", "id: "+tc.id, 1), "").Data, 0644); err != nil {
			t.Fatal(err)
		}
		p := plan("I", 2026, worktree, vacant, verifyProject)
		if p.Result != "blocked" || len(p.Changes) != 0 || p.Checks["validation"] != "failed" || len(p.Diagnostics) != 1 || p.Diagnostics[0].Code != tc.code {
			t.Fatal(p.display())
		}
	}
}

func TestArchiveUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"--dry-run"}, {"I"}, {"I", "J", "--dry-run"}, {"I", "--dry-run", "--apply"}} {
		if archive(args, io.Discard, io.Discard) != 2 {
			t.Fatal(args)
		}
	}
}
