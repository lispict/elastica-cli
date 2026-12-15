package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"reflect"
	"slices"
	"strings"
	"testing/fstest"
	"time"
)

type position struct {
	Location
	Column int `json:"column,omitempty"`
}

type failure struct {
	Code      string     `json:"code"`
	Message   string     `json:"message"`
	Locations []position `json:"locations"`
}

type archiveWarning struct {
	Code       string   `json:"code"`
	Location   position `json:"location"`
	TargetID   string   `json:"target_id"`
	TargetPath string   `json:"target_path"`
}

type change struct {
	Source     string  `json:"source"`
	Line       int     `json:"line"`
	Column     int     `json:"column"`
	Before     string  `json:"before"`
	After      string  `json:"after"`
	TargetID   *string `json:"target_id"`
	TargetPath string  `json:"target_path"`
}

type preview struct {
	Result      string            `json:"result"`
	ID          string            `json:"issue_id"`
	Year        int               `json:"utc_year"`
	From        *string           `json:"from"`
	To          *string           `json:"to"`
	Checks      map[string]string `json:"checks"`
	Changes     []change          `json:"changes"`
	Diagnostics []failure         `json:"diagnostics"`
	Warnings    []archiveWarning  `json:"warnings,omitempty"`
}

func (p *preview) block(check, code, msg string, locs ...position) {
	p.Checks[check] = "failed"
	p.Diagnostics = append(p.Diagnostics, failure{code, msg, append([]position{}, locs...)})
}

func (p *preview) invalid(check string, err error) {
	if d, ok := err.(*Diagnostic); ok {
		locs := []position{{Location: d.Location}}
		if d.previous != nil {
			locs = append(locs, position{Location: *d.previous})
		}
		p.block(check, d.Code, d.Message, locs...)
		return
	}
	p.block(check, "INPUT_ERROR", err.Error())
}

func at(file string, line int) position { return position{Location: Location{file, line}} }

// Keep the Git file selection separate from the actual bytes on disk.
// MapFS provides the same fs.FS API as the existing full validator.
func worktree() (fstest.MapFS, error) {
	root, err := os.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	defer root.Close()
	if _, err = root.Lstat(".git"); err != nil {
		return nil, err
	}
	out, err := exec.Command("git", "--no-optional-locks", "-c", "core.fsmonitor=false", "ls-files", "-z", "--cached", "--others", "--exclude-standard").Output()
	if err != nil {
		return nil, err
	}
	files := fstest.MapFS{}
	for _, name := range strings.Split(string(out), "\x00") {
		if name == "" {
			continue
		}
		if !fs.ValidPath(name) {
			return nil, fmt.Errorf("invalid path %q", name)
		}
		for dir := path.Dir(name); dir != "."; dir = path.Dir(dir) {
			if _, seen := files[dir]; seen {
				break
			}
			info, e := root.Lstat(dir)
			if os.IsNotExist(e) {
				break
			}
			if e != nil {
				return nil, e
			}
			if !info.IsDir() {
				return nil, problem("INVALID_DIRECTORY", Location{dir, 0}, "expected directory")
			}
			files[dir] = &fstest.MapFile{Mode: fs.ModeDir | 0755}
		}
		info, e := root.Lstat(name)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return nil, e
		}
		if !info.Mode().IsRegular() {
			return nil, problem("UNSUPPORTED_FILE", Location{name, 0}, "expected regular file")
		}
		f := &fstest.MapFile{}
		if markdown(name) || strings.HasSuffix(name, ".yaml") || name == ledgerFile {
			f.Data, e = root.ReadFile(name)
			if e != nil {
				return nil, e
			}
		}
		files[name] = f
	}
	return files, nil
}

func markdown(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdown":
		return true
	}
	return false
}

// Check even ignored files, empty directories and dangling symlinks.
func vacant(dest string) error {
	for dir := dest; dir != "."; dir = path.Dir(dir) {
		info, e := os.Lstat(dir)
		if os.IsNotExist(e) {
			continue
		}
		if e != nil {
			return e
		}
		if dir == dest || !info.IsDir() {
			return problem("DESTINATION_EXISTS", Location{dir, 0}, "destination occupied")
		}
	}
	base := []string{"--no-optional-locks", "-c", "core.fsmonitor=false"}
	tracked, err := exec.Command("git", append(base, "--literal-pathspecs", "ls-files", "--cached", "-z", "--", dest)...).Output()
	if err != nil {
		return fmt.Errorf("cannot check archive destination in Git index: %w", err)
	}
	if len(tracked) != 0 {
		return problem("DESTINATION_EXISTS", Location{dest, 0}, "destination occupied in Git index")
	}
	err = exec.Command("git", append(base, "check-ignore", "-q", "--", "./"+dest)...).Run()
	if err == nil {
		return problem("DESTINATION_IGNORED", Location{dest, 0}, "destination is ignored by Git")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		return fmt.Errorf("cannot check whether Git ignores archive destination: %w", err)
	}
	return nil
}

func ids(rows []*issue) []string {
	r := make([]string, len(rows))
	for i, row := range rows {
		r[i] = row.id
	}
	slices.Sort(r)
	return r
}

func sameHistory(a, b *snapshot) bool {
	if !slices.Equal(ids(a.history("", false)), ids(b.history("", false))) || len(a.issues) != len(b.issues) {
		return false
	}
	targets := map[string]bool{}
	for _, row := range a.issues {
		other := b.issueByID[row.id]
		// Compare the entire YAML, including decision reasons and retirement records.
		if other == nil || !reflect.DeepEqual(row.node, other.node) {
			return false
		}
		for _, id := range row.targets {
			targets[id] = true
		}
	}
	for id := range targets {
		if !slices.Equal(ids(a.history(id, true)), ids(b.history(id, true))) {
			return false
		}
	}
	return true
}

// Git selects documents for link editing, but --project also reads ignored
// definitions. Never claim a successful preview for a smaller set of IDs.
func verifyProject(selected *snapshot) error {
	root, err := os.OpenRoot(".")
	if err != nil {
		return err
	}
	defer root.Close()
	full, err := newSnapshot(root.FS(), true)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(full.reg.ids)) {
		if _, ok := selected.reg.ids[id]; !ok {
			return problem("INPUT_SCOPE_MISMATCH", full.reg.ids[id], "project ID %s missing from Git selection", id)
		}
	}
	if !maps.Equal(full.reg.retired, selected.reg.retired) {
		return problem("INPUT_SCOPE_MISMATCH", Location{ledgerFile, 0}, "retirement ledger differs from Git selection")
	}
	return nil
}

func plan(id string, year int, read func() (fstest.MapFS, error), free func(string) error, verify func(*snapshot) error) preview {
	p := preview{
		Result: "blocked", ID: id, Year: year,
		Checks:  map[string]string{"validation": "not_run", "links": "not_run", "history": "not_run", "inputs": "not_run"},
		Changes: []change{}, Diagnostics: []failure{},
	}
	files, e := read()
	if e != nil {
		p.invalid("inputs", e)
		return p
	}
	before, e := newSnapshot(files, true)
	if e != nil {
		p.invalid("validation", e)
		return p
	}
	row := before.issueByID[id]
	if row == nil {
		p.block("validation", "UNKNOWN_ISSUE", id)
		return p
	}
	from := row.path
	p.From = &from
	if row.status != "closed" {
		p.block("validation", "ISSUE_NOT_CLOSED", id, at(from, fields(row.node)["status"].Line))
		return p
	}
	to := from
	moving := path.Dir(from) == path.Join(before.docs, "issues")
	var changes []change
	if moving {
		to = path.Join(before.docs, "archive/issues", fmt.Sprintf("%04d", year), path.Base(from))
		p.To = &to
		if _, e := fs.Stat(files, to); e == nil {
			p.block("validation", "DESTINATION_EXISTS", to, at(to, 0))
			return p
		}
		if e = free(to); e != nil {
			p.invalid("inputs", e)
			return p
		}
		next := maps.Clone(files)
		var want map[string][]string
		changes, want = p.links(before, files, next, from, to)
		if len(p.Diagnostics) > 0 {
			return p
		}
		next[to] = next[from]
		delete(next, from)
		after, e := newSnapshot(next, true)
		if e != nil {
			p.invalid("validation", e)
			return p
		}
		p.Checks["validation"] = "passed"
		extra, got := p.links(after, next, maps.Clone(next), to, to)
		if len(p.Diagnostics) > 0 {
			return p
		}
		if len(extra) > 0 || !reflect.DeepEqual(want, got) {
			p.block("links", "LINK_CHANGED", "link targets differ after move")
			return p
		}
		p.Checks["links"] = "passed"
		if !sameHistory(before, after) {
			p.block("history", "HISTORY_CHANGED", id)
			return p
		}
		p.Checks["history"] = "passed"
	} else {
		p.To = &to
		p.Checks["validation"] = "passed"
	}
	if verify != nil {
		if e = verify(before); e != nil {
			p.invalid("validation", e)
			return p
		}
	}
	again, e := read()
	if e != nil {
		p.invalid("inputs", e)
		return p
	}
	for _, name := range slices.Sorted(maps.Keys(mergeFiles(files, again))) {
		if !reflect.DeepEqual(files[name], again[name]) {
			p.block("inputs", "INPUT_CHANGED", name, at(name, 0))
		}
	}
	if moving {
		if e = free(to); e != nil {
			p.invalid("inputs", e)
		}
	}
	if len(p.Diagnostics) > 0 {
		return p
	}
	p.Checks["inputs"] = "passed"
	p.Result = "already_archived"
	if moving {
		p.Result = "planned"
		p.Changes = append(p.Changes, changes...)
	}
	return p
}

func mergeFiles(a, b fstest.MapFS) fstest.MapFS { out := maps.Clone(a); maps.Copy(out, b); return out }

func (p preview) display() string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s  %s  UTC %d  書き込みなし\n", p.ID, p.Result, p.Year)
	if p.From != nil && p.To != nil {
		fmt.Fprintf(&b, "%s → %s\n", *p.From, *p.To)
	}
	if p.Result == "planned" {
		sources := map[string]bool{}
		out := 0
		for _, c := range p.Changes {
			sources[c.Source] = true
			if c.Source == *p.From {
				out++
			}
		}
		fmt.Fprintf(&b, "リンク変更 %dファイル・%dか所（Issue への参照 %d、Issue からの参照 %d）\n", len(sources), len(p.Changes), len(p.Changes)-out, out)
		for _, c := range p.Changes {
			target := c.TargetPath
			if c.TargetID != nil {
				target = *c.TargetID
			}
			fmt.Fprintf(&b, "\n%s:%d:%d → %s\n- %s\n+ %s\n", c.Source, c.Line, c.Column, target, c.Before, c.After)
		}
	}
	for _, d := range p.Diagnostics {
		fmt.Fprintf(&b, "%s %s", d.Code, d.Message)
		for _, l := range d.Locations {
			fmt.Fprintf(&b, " %s:%d:%d", l.File, l.Line, l.Column)
		}
		fmt.Fprintln(&b)
	}
	for _, w := range p.Warnings {
		l := w.Location
		fmt.Fprintf(&b, "警告 %s %s:%d:%d → %s (%s) 既存の保管文書は変更しない\n",
			w.Code, l.File, l.Line, l.Column, w.TargetID, w.TargetPath)
	}
	for _, key := range []string{"validation", "links", "history", "inputs"} {
		fmt.Fprintf(&b, "%s=%s  ", key, p.Checks[key])
	}
	fmt.Fprintln(&b)
	return b.String()
}

func archive(args []string, stdout, stderr io.Writer) int {
	if isHelp(args) {
		return writeHelp(stdout, stderr, archiveUsage)
	}
	if (len(args) != 2 && len(args) != 3) || strings.TrimSpace(args[0]) == "" || strings.HasPrefix(args[0], "-") || args[1] != "--dry-run" || (len(args) == 3 && args[2] != "--json") {
		fmt.Fprintln(stderr, archiveUsage)
		return 2
	}
	p := plan(args[0], time.Now().UTC().Year(), worktree, vacant, verifyProject)
	var err error
	if len(args) == 3 {
		err = json.NewEncoder(stdout).Encode(p)
	} else {
		_, err = fmt.Fprint(stdout, p.display())
	}
	if err != nil {
		return fail(stderr, err)
	}
	if p.Result == "blocked" {
		return 1
	}
	return 0
}
