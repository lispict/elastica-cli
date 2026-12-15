package main

// Project-wide checks that mirror experiments/project.rb: ID registry and
// retirement ledger, issues (active and archived), decision and retirement
// records, radix and solum (formerly habitat) documents, and inheritance records.

import (
	"errors"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

var (
	revisionPattern  = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)
	retiredAtPattern = regexp.MustCompile(`^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$`)
	archiveYear      = regexp.MustCompile(`^[0-9]{4}$`)
	headingPattern   = regexp.MustCompile(`(?m)^## ([^\r\n]+)\r?$`)
	radixLinkPattern = regexp.MustCompile(`^(?:\.\.?/)*radix/[^/#]+\.md#.+$`)
)

// Provisional: the decision outcomes are fixed in code until the developer
// decides whether the vocabulary belongs in the input metamodel.
var outcomes = map[string]bool{"accepted": true, "deferred": true, "rejected": true}

const ledgerFile = "retired-ids.txt"

// registry holds every ID of a project snapshot: the project, domain names,
// specifications, issues, rule collections and radix references.
type registry struct {
	retired map[string]bool
	ids     map[string]Location
}

func (r *registry) register(id string, loc Location) error {
	if r.retired[id] {
		return problem("RETIRED_ID_REUSE", loc, "%s is listed in %s", id, ledgerFile)
	}
	if prev, ok := r.ids[id]; ok {
		d := problem("DUPLICATE_ID", loc, "%s first defined at %s:%d", id, prev.File, prev.Line)
		d.previous = &prev
		return d
	}
	r.ids[id] = loc
	return nil
}

type decision struct {
	key, revision, outcome, scope string
	targets                       []string
}

type issue struct {
	id, status, path string
	targets          []string
	decisions        []decision
	node             *yaml.Node
}

type retirement struct {
	replacedBy []string
	lines      []int
	file       string
}

type counts struct {
	specs, relations, issues, decisions, radixReferences  int
	radices, habitats, uses, inheritedRules, localChanges int
}

type snapshot struct {
	root        fs.FS
	project     document
	docs        string
	rules       string
	model       *model
	graph       *Graph
	specAnchors map[specAnchor]string
	kinds       map[string]string
	reg         *registry
	issues      []*issue
	issueByID   map[string]*issue
	retirements map[string]*retirement
	retireOrder []string
	radices     map[string]string
	collections map[string]bool
	inlineSpecs map[string]bool
	counts      counts
}

func newSnapshot(root fs.FS, full bool) (*snapshot, error) {
	s := &snapshot{root: root, reg: &registry{retired: map[string]bool{}, ids: map[string]Location{}},
		issueByID: map[string]*issue{}, retirements: map[string]*retirement{},
		radices: map[string]string{}, collections: map[string]bool{}, inlineSpecs: map[string]bool{}}
	if full {
		retired, err := readLedger(root)
		if err != nil {
			return nil, err
		}
		s.reg.retired = retired
	}
	var err error
	if s.project, err = readDoc(root, "PROJECT.md"); err != nil {
		return nil, err
	}
	if s.docs, err = s.project.docsPath(); err != nil {
		return nil, err
	}
	if full {
		if err = s.startProject(); err != nil {
			return nil, err
		}
	}
	if err = s.registerProject(); err != nil {
		return nil, err
	}
	if s.model, err = loadModel(root, s.docs); err != nil {
		return nil, err
	}
	if full {
		if err = s.model.requireFields(path.Join(s.docs, "metamodel/model.yaml")); err != nil {
			return nil, err
		}
		if err = s.checkPaths(); err != nil {
			return nil, err
		}
	}
	if err = s.loadSpecs(); err != nil {
		return nil, err
	}
	if !full {
		return s, nil
	}
	if err = s.loadIssues(); err != nil {
		return nil, err
	}
	if err = s.checkRetirements(); err != nil {
		return nil, err
	}
	if err = s.loadRules(); err != nil {
		return nil, err
	}
	if err = s.checkInheritance(); err != nil {
		return nil, err
	}
	s.counts.specs, s.counts.relations = len(s.graph.Definitions), len(s.graph.Edges)
	s.counts.issues, s.counts.radices, s.counts.habitats = len(s.issues), len(s.radices), len(s.collections)
	return s, nil
}

// registerProject enters the project ID into the registry.
func (s *snapshot) registerProject() error {
	id := s.project.fields["id"]
	return s.reg.register(id.Value, Location{s.project.file, id.Line})
}

// readLedger reads retired-ids.txt: one ID per line, no blanks, padding or repeats.
func readLedger(root fs.FS) (map[string]bool, error) {
	out := map[string]bool{}
	info, err := fs.Stat(root, ledgerFile)
	if errors.Is(err, fs.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return nil, ioProblem(ledgerFile, err)
	}
	if !info.Mode().IsRegular() {
		return nil, problem("READ_ERROR", Location{ledgerFile, 0}, "expected regular file")
	}
	b, err := fs.ReadFile(root, ledgerFile)
	if err != nil {
		return nil, ioProblem(ledgerFile, err)
	}
	data := string(b)
	if data == "" {
		return out, nil
	}
	lines := strings.Split(strings.TrimSuffix(data, "\n"), "\n")
	for i, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		if strings.Trim(line, " \t\n\v\f\r\x00") != line || line == "" {
			return nil, problem("INVALID_RETIRED_LEDGER", Location{ledgerFile, i + 1}, "empty line or surrounding whitespace")
		}
		if out[line] {
			return nil, problem("INVALID_RETIRED_LEDGER", Location{ledgerFile, i + 1}, "duplicate ID %s", line)
		}
		out[line] = true
	}
	return out, nil
}

// startProject checks the PROJECT.md sections that precede path resolution.
func (s *snapshot) startProject() error {
	if n := s.project.fields["development"]; n != nil {
		if err := checkDevelopment(s.project.file, n); err != nil {
			return err
		}
	}
	rules, err := s.project.pathSetting("elastica")
	if err != nil {
		return err
	}
	s.rules = rules
	for _, dir := range []string{s.docs, s.rules} {
		info, err := fs.Stat(s.root, dir)
		if err != nil {
			return ioProblem(dir, err)
		}
		if !info.IsDir() {
			return problem("NOT_DIRECTORY", Location{dir, 0}, "expected directory")
		}
	}
	return nil
}

func checkDevelopment(file string, n *yaml.Node) error {
	if n.Kind != yaml.MappingNode {
		return problem("INVALID_TYPE", Location{file, n.Line}, "development: expected mapping")
	}
	settings := fields(n)
	for _, key := range []string{"version_control", "commit_policy"} {
		if v, ok := settings[key]; ok {
			if _, err := text(file, "development."+key, v); err != nil {
				return err
			}
		}
	}
	branches, ok := settings["branches"]
	if !ok {
		return nil
	}
	if branches.Kind != yaml.MappingNode {
		return problem("INVALID_TYPE", Location{file, branches.Line}, "development.branches: expected mapping")
	}
	for i := 0; i < len(branches.Content); i += 2 {
		name, branch := branches.Content[i], branches.Content[i+1]
		if _, err := text(file, "branch", name); err != nil {
			return err
		}
		if branch.Kind != yaml.MappingNode {
			return problem("INVALID_TYPE", Location{file, branch.Line}, "branches.%s: expected mapping", name.Value)
		}
		if _, err := text(file, "branches."+name.Value+".role", fields(branch)["role"]); err != nil {
			return err
		}
	}
	return nil
}

// checkPaths validates paths with the model's paths record and registers domain names.
func (s *snapshot) checkPaths() error {
	n := s.project.fields["paths"]
	if n == nil {
		n = &yaml.Node{Kind: yaml.MappingNode}
	}
	if err := s.model.validate(s.project.file, "paths", "paths", n); err != nil {
		return err
	}
	for _, item := range s.model.domainItems {
		if err := s.reg.register(item.Value, Location{s.model.domainFile, item.Line}); err != nil {
			return err
		}
	}
	return nil
}

func strs(n *yaml.Node) []string {
	out := make([]string, 0, len(n.Content))
	for _, item := range n.Content {
		out = append(out, item.Value)
	}
	return out
}

// resolveSpecs requires every ID to be a current specification. Retired IDs
// get their own code.
func (s *snapshot) resolveSpecs(file, field string, ids []string, lines func(int) int) error {
	for i, id := range ids {
		if s.reg.retired[id] {
			return problem("RETIRED_REFERENCE", Location{file, lines(i)}, "%s: %s is retired", field, id)
		}
	}
	for i, id := range ids {
		if _, ok := s.graph.Definitions[id]; !ok {
			return problem("UNKNOWN_REFERENCE", Location{file, lines(i)}, "%s: unknown spec %s", field, id)
		}
	}
	return nil
}

func lineOf(n *yaml.Node) func(int) int {
	return func(i int) int {
		if n != nil && i < len(n.Content) {
			return n.Content[i].Line
		}
		return 0
	}
}

// --- issues -------------------------------------------------------------

// rubyExt mimics File.extname: a leading dot starts a name, not an extension.
func rubyExt(name string) string {
	trimmed := strings.TrimLeft(name, ".")
	if i := strings.LastIndex(trimmed, "."); i > 0 {
		return trimmed[i:]
	}
	return ""
}

// optionalDir reports whether dir exists. Only a missing path counts as absent:
// broken links, links out of the project and non-directories are errors.
func (s *snapshot) optionalDir(dir string) (bool, error) {
	if _, err := fs.Lstat(s.root, dir); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, ioProblem(dir, err)
	}
	info, err := fs.Stat(s.root, dir)
	if err != nil {
		return false, ioProblem(dir, err)
	}
	if !info.IsDir() {
		return false, problem("NOT_DIRECTORY", Location{dir, 0}, "expected directory")
	}
	return true, nil
}

// issueDocuments lists the Markdown files directly inside dir. Anything that
// is not a regular file (after following links) is an error.
func (s *snapshot) issueDocuments(dir string) ([]string, error) {
	entries, err := fs.ReadDir(s.root, dir)
	if err != nil {
		return nil, ioProblem(dir, err)
	}
	var out []string
	for _, e := range entries {
		file := path.Join(dir, e.Name())
		regular := e.Type().IsRegular()
		if e.Type()&fs.ModeSymlink != 0 { // only a link needs resolving
			info, err := fs.Stat(s.root, file)
			if err != nil {
				return nil, ioProblem(file, err)
			}
			regular = info.Mode().IsRegular()
		}
		if !regular {
			return nil, problem("NOT_REGULAR_FILE", Location{file, 0}, "expected regular file")
		}
		if rubyExt(e.Name()) == ".md" {
			out = append(out, file)
		}
	}
	return out, nil
}

type issueFile struct {
	path     string
	archived bool
}

// eachIssueFile visits active issues first, then archived ones by year. A file
// is checked before the next one is listed, so the first error is the first in
// that order.
func (s *snapshot) eachIssueFile(visit func(issueFile) error) error {
	active := path.Join(s.docs, "issues")
	ok, err := s.optionalDir(active)
	if err != nil {
		return err
	}
	if ok {
		files, err := s.issueDocuments(active)
		if err != nil {
			return err
		}
		for _, f := range files {
			if err := visit(issueFile{f, false}); err != nil {
				return err
			}
		}
	}
	archive := path.Join(s.docs, "archive")
	if ok, err = s.optionalDir(archive); err != nil || !ok {
		return err
	}
	years := path.Join(archive, "issues")
	if ok, err = s.optionalDir(years); err != nil || !ok {
		return err
	}
	entries, err := fs.ReadDir(s.root, years)
	if err != nil {
		return ioProblem(years, err)
	}
	for _, e := range entries {
		name, dir := e.Name(), path.Join(years, e.Name())
		if strings.HasPrefix(name, ".") && rubyExt(name) != ".md" && e.Type().IsRegular() {
			continue
		}
		if !archiveYear.MatchString(name) {
			return problem("INVALID_ARCHIVE_YEAR", Location{dir, 0}, "expected a four digit year directory")
		}
		info, err := fs.Stat(s.root, dir)
		if err != nil {
			return ioProblem(dir, err)
		}
		if !info.IsDir() {
			return problem("INVALID_ARCHIVE_YEAR", Location{dir, 0}, "expected a four digit year directory")
		}
		files, err := s.issueDocuments(dir)
		if err != nil {
			return err
		}
		for _, f := range files {
			if err := visit(issueFile{f, true}); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *snapshot) loadIssues() error {
	return s.eachIssueFile(func(f issueFile) error {
		n, err := s.checkIssue(f)
		s.counts.decisions += n
		return err
	})
}

func (s *snapshot) checkIssue(f issueFile) (int, error) {
	d, err := readDoc(s.root, f.path)
	if err != nil {
		return 0, err
	}
	if err := s.model.validate(d.file, "issue", "issue", d.node); err != nil {
		return 0, err
	}
	if err := s.register(d, "id"); err != nil {
		return 0, err
	}
	row := &issue{id: d.fields["id"].Value, status: d.fields["status"].Value, path: f.path,
		targets: strs(d.fields["targets"]), node: d.node}
	if f.archived && row.status != "closed" {
		return 0, problem("ISSUE_NOT_CLOSED", Location{d.file, d.fields["status"].Line},
			"archived issue %s must have status closed", row.id)
	}
	// A retired target stays readable as history; the ledger checks follow below.
	targets := d.fields["targets"]
	for i, id := range row.targets {
		if s.reg.retired[id] {
			continue
		}
		if _, ok := s.graph.Definitions[id]; !ok {
			return 0, problem("UNKNOWN_REFERENCE", Location{d.file, targets.Content[i].Line}, "targets: unknown spec %s", id)
		}
	}
	s.issues = append(s.issues, row)
	s.issueByID[row.id] = row
	if n := d.fields["retirements"]; n != nil {
		for _, item := range n.Content {
			if err := s.checkRetirement(d.file, row, item); err != nil {
				return 0, err
			}
		}
	}
	n := d.fields["decisions"]
	if n == nil {
		return 0, nil
	}
	keys := map[string]bool{}
	for _, item := range n.Content {
		f := fields(item)
		dec := decision{key: f["key"].Value, targets: strs(f["targets"]), revision: f["revision"].Value,
			outcome: f["outcome"].Value, scope: f["scope"].Value}
		loc := func(field string) Location { return Location{d.file, f[field].Line} }
		if keys[dec.key] {
			return 0, problem("DUPLICATE_DECISION", loc("key"), "duplicate decision %s", dec.key)
		}
		keys[dec.key] = true
		if len(dec.targets) == 0 {
			return 0, problem("EMPTY_TARGETS", loc("targets"), "%s: empty targets", dec.key)
		}
		inIssue := map[string]bool{}
		for _, id := range row.targets {
			inIssue[id] = true
		}
		for _, id := range dec.targets {
			if !inIssue[id] {
				return 0, problem("OUTSIDE_ISSUE_TARGETS", loc("targets"), "%s: %s is not a target of the issue", dec.key, id)
			}
		}
		if !outcomes[dec.outcome] {
			return 0, problem("INVALID_OUTCOME", loc("outcome"), "%s: invalid outcome %s", dec.key, dec.outcome)
		}
		if !revisionPattern.MatchString(dec.revision) {
			return 0, problem("INVALID_REVISION", loc("revision"), "%s: invalid revision", dec.key)
		}
		if base := f["base"]; base != nil && !revisionPattern.MatchString(base.Value) {
			return 0, problem("INVALID_REVISION", loc("base"), "%s: invalid base", dec.key)
		}
		row.decisions = append(row.decisions, dec)
	}
	return len(n.Content), nil
}

func (s *snapshot) checkRetirement(file string, row *issue, item *yaml.Node) error {
	f := fields(item)
	id := f["id"].Value
	at := func(field string) Location { return Location{file, f[field].Line} }
	if !s.reg.retired[id] {
		return problem("MISSING_LEDGER_ENTRY", at("id"), "%s is not listed in %s", id, ledgerFile)
	}
	if !contains(row.targets, id) {
		return problem("MISSING_ISSUE_TARGET", at("id"), "%s is not a target of issue %s", id, row.id)
	}
	if _, ok := s.retirements[id]; ok {
		return problem("DUPLICATE_RETIREMENT", at("id"), "duplicate retirement %s", id)
	}
	if !revisionPattern.MatchString(f["revision"].Value) {
		return problem("INVALID_REVISION", at("revision"), "%s: invalid revision", id)
	}
	stamp := f["retired_at"].Value
	if t, err := time.Parse(time.RFC3339, stamp); err != nil || !retiredAtPattern.MatchString(stamp) ||
		t.UTC().Format("2006-01-02T15:04:05Z") != stamp {
		return problem("INVALID_RETIRED_AT", at("retired_at"), "%s: retired_at must be a UTC time like 2026-01-02T03:04:05Z", id)
	}
	successors := strs(f["replaced_by"])
	seen := map[string]bool{}
	for _, next := range successors {
		if next == id || seen[next] {
			return problem("INVALID_REPLACEMENT", at("replaced_by"), "%s: replaced_by repeats an ID or names itself", id)
		}
		seen[next] = true
	}
	lines := make([]int, len(f["replaced_by"].Content))
	for i, c := range f["replaced_by"].Content {
		lines[i] = c.Line
	}
	s.retirements[id] = &retirement{replacedBy: successors, lines: lines, file: file}
	s.retireOrder = append(s.retireOrder, id)
	return nil
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

// checkRetirements requires a record for every retired target and resolves replacements.
func (s *snapshot) checkRetirements() error {
	for _, row := range s.issues {
		var missing []string
		for _, id := range row.targets {
			if s.reg.retired[id] && s.retirements[id] == nil && !contains(missing, id) {
				missing = append(missing, id)
			}
		}
		if len(missing) > 0 {
			return problem("MISSING_RETIREMENT", Location{row.path, fields(row.node)["targets"].Line},
				"issue %s: missing retirement for %s", row.id, strings.Join(missing, ", "))
		}
	}
	for _, id := range s.retireOrder {
		r := s.retirements[id]
		var ids []string
		var lines []int
		for i, next := range r.replacedBy {
			if s.retirements[next] == nil {
				ids, lines = append(ids, next), append(lines, r.lines[i])
			}
		}
		if err := s.resolveSpecs(r.file, "replacements for "+id, ids, func(i int) int { return lines[i] }); err != nil {
			return err
		}
	}
	return nil
}

// --- radix, habitat, inheritance ----------------------------------------

// ruleFiles lists the Markdown documents of dir, excluding README.md.
func (s *snapshot) ruleFiles(dir string) ([]string, error) {
	full := path.Join(s.rules, dir)
	entries, err := fs.ReadDir(s.root, full)
	if err != nil {
		return nil, ioProblem(full, err)
	}
	var out []string
	found := false
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".md") || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		found = true
		if e.Name() != "README.md" {
			out = append(out, path.Join(full, e.Name()))
		}
	}
	if !found {
		return nil, problem("NO_INPUTS", Location{full, 0}, "no Markdown documents")
	}
	if len(out) == 0 {
		return nil, problem("NO_INPUTS", Location{full, 0}, "no rule documents besides README.md")
	}
	return out, nil
}

func (s *snapshot) loadRules() error {
	var files []string
	var err error
	if s.model.collection() == "habitat" {
		if err := s.loadRadices("radix"); err != nil {
			return err
		}
		files, err = s.ruleFiles("habitat")
		if err != nil {
			return err
		}
	} else {
		dir := path.Join(s.rules, "solum")
		entries, err := fs.ReadDir(s.root, dir)
		if err != nil {
			return ioProblem(dir, err)
		}
		dirs := []string{"radix"}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				return problem("INVALID_PATH", Location{path.Join(dir, entry.Name()), 0}, "symlinked collection")
			}
			if !entry.IsDir() {
				continue
			}
			files = append(files, path.Join(dir, entry.Name(), "README.md"))
			dirs = append(dirs, path.Join("solum", entry.Name(), "radix"))
		}
		if len(files) == 0 {
			return problem("NO_INPUTS", Location{dir, 0}, "no solum directories")
		}
		// Load every local radix before resolving uses, including forward references.
		for _, subdir := range dirs {
			ok, err := s.optionalDir(path.Join(s.rules, subdir))
			if err != nil {
				return err
			}
			if ok {
				if err := s.loadRadices(subdir); err != nil {
					return err
				}
			}
		}
		if err := s.loadRadixSpecs(); err != nil {
			return err
		}
	}
	for _, file := range files {
		n, err := s.checkCollection(file)
		if err != nil {
			return err
		}
		s.counts.uses += n
	}
	return nil
}

func (s *snapshot) loadRadixSpecs() error {
	file := path.Join(s.docs, "metamodel/radix-specs.yaml")
	if _, err := fs.Lstat(s.root, file); errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return ioProblem(file, err)
	}
	root, err := readYAML(s.root, file, false)
	if err != nil {
		return err
	}
	if root.Kind != yaml.MappingNode {
		return problem("INVALID_TYPE", where(file, root), "expected radix ID to specification list mapping")
	}
	for i := 0; i < len(root.Content); i += 2 {
		k, ids := root.Content[i], root.Content[i+1]
		if _, ok := s.radices[k.Value]; !ok {
			return problem("UNKNOWN_RADIX", where(file, k), "unknown radix: %s", k.Value)
		}
		if s.inlineSpecs[k.Value] {
			return problem("DUPLICATE_RADIX_SPECS", where(file, k), "%s already declares specs in references", k.Value)
		}
		if ids.Kind != yaml.SequenceNode {
			return problem("INVALID_TYPE", where(file, ids), "expected list for %s", k.Value)
		}
		if len(ids.Content) == 0 {
			return problem("EMPTY_SPECS", where(file, ids), "%s: empty specs", k.Value)
		}
		for _, item := range ids.Content {
			if _, err := text(file, k.Value, item); err != nil {
				return err
			}
		}
		if err := s.resolveSpecs(file, k.Value, strs(ids), lineOf(ids)); err != nil {
			return err
		}
		s.counts.radixReferences += len(ids.Content)
	}
	return nil
}

func (s *snapshot) loadRadices(dir string) error {
	files, err := s.ruleFiles(dir)
	if err != nil {
		return err
	}
	for _, file := range files {
		n, err := s.checkRadix(file)
		if err != nil {
			return err
		}
		s.counts.radixReferences += n
	}
	return nil
}

func (s *snapshot) checkRadix(file string) (int, error) {
	d, err := readDoc(s.root, file)
	if err != nil {
		return 0, err
	}
	refs := d.fields["references"]
	switch {
	case refs == nil:
		return 0, problem("MISSING_FIELD", Location{file, 0}, "missing references")
	case refs.Kind != yaml.SequenceNode:
		return 0, problem("INVALID_TYPE", Location{file, refs.Line}, "expected references list")
	case len(refs.Content) == 0:
		return 0, problem("EMPTY_REFERENCES", Location{file, refs.Line}, "references must not be empty")
	}
	var sections []string
	total := 0
	for _, row := range refs.Content {
		if err := s.model.validate(file, "references", "radix_reference", row); err != nil {
			return 0, err
		}
		f := fields(row)
		id, section := f["id"].Value, f["section"].Value
		if err := s.reg.register(id, Location{file, f["id"].Line}); err != nil {
			return 0, err
		}
		s.radices[id] = file + "#" + section
		sections = append(sections, section)
		specs := f["specs"]
		if specs == nil {
			continue
		}
		s.inlineSpecs[id] = true
		if len(specs.Content) == 0 {
			return 0, problem("EMPTY_SPECS", Location{file, specs.Line}, "%s: empty specs", section)
		}
		if err := s.resolveSpecs(file, section, strs(specs), lineOf(specs)); err != nil {
			return 0, err
		}
		total += len(specs.Content)
	}
	var headings []string
	for _, m := range headingPattern.FindAllStringSubmatch(d.body, -1) {
		headings = append(headings, m[1])
	}
	if !sameSections(sections, headings) {
		return 0, problem("SECTION_MISMATCH", Location{file, refs.Line}, "sections %q differ from headings %q", sections, headings)
	}
	return total, nil
}

// sameSections requires the unique section names to match the ## headings exactly.
func sameSections(names, headings []string) bool {
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			return false
		}
		seen[name] = true
	}
	a, b := append([]string(nil), names...), append([]string(nil), headings...)
	sort.Strings(a)
	sort.Strings(b)
	return len(a) == len(b) && strings.Join(a, "\x00") == strings.Join(b, "\x00")
}

func (s *snapshot) checkCollection(file string) (int, error) {
	d, err := readDoc(s.root, file)
	if err != nil {
		return 0, err
	}
	if err := s.model.validate(file, s.model.collection(), s.model.collection(), d.node); err != nil {
		return 0, err
	}
	if err := s.register(d, "id"); err != nil {
		return 0, err
	}
	s.collections[d.fields["id"].Value] = true
	uses := d.fields["uses"]
	ids := strs(uses)
	seen := map[string]bool{}
	for i, id := range ids {
		if seen[id] {
			return 0, problem("DUPLICATE_USES", Location{file, uses.Content[i].Line}, "duplicate uses %s", id)
		}
		seen[id] = true
	}
	for i, id := range ids {
		if _, ok := s.radices[id]; !ok {
			return 0, problem("UNKNOWN_RADIX", Location{file, uses.Content[i].Line}, "unknown radix: %s", id)
		}
	}
	// Links in the guide table must point at the sections listed in uses.
	var links, expected []string
	for _, link := range parsePage([]byte(d.body)).refs {
		if link.unsupported || !radixLinkPattern.MatchString(link.raw) {
			continue
		}
		dest := path.Join(path.Dir(file), link.raw)
		if !contains(links, dest) {
			links = append(links, dest)
		}
	}
	for _, id := range ids {
		expected = append(expected, s.radices[id])
	}
	if len(links) > 0 && !sameSections(links, expected) {
		return 0, problem("RADIX_LINK_MISMATCH", Location{file, uses.Line}, "links %q differ from uses %q", links, expected)
	}
	return len(ids), nil
}

func (s *snapshot) checkInheritance() error {
	file := s.project.file
	n := s.project.fields["inheritance"]
	if n == nil {
		return nil
	}
	if n.Kind != yaml.SequenceNode {
		return problem("INVALID_TYPE", Location{file, n.Line}, "inheritance: expected list")
	}
	targets := map[string]bool{}
	for _, source := range n.Content {
		if err := s.model.validate(file, "inheritance", "rule_source", source); err != nil {
			return err
		}
		f := fields(source)
		if !revisionPattern.MatchString(f["revision"].Value) {
			return problem("INVALID_REVISION", Location{file, f["revision"].Line}, "inheritance: invalid revision")
		}
		if len(f["rules"].Content) == 0 {
			return problem("EMPTY_RULES", Location{file, f["rules"].Line}, "inheritance: empty rules")
		}
		for _, rule := range f["rules"].Content {
			r := fields(rule)
			id := r["target"].Value
			if _, ok := s.radices[id]; !ok && !s.collections[id] {
				return problem("UNKNOWN_RULE", Location{file, r["target"].Line}, "unknown rule %s", id)
			}
			if targets[id] {
				return problem("DUPLICATE_SOURCE", Location{file, r["target"].Line}, "duplicate source for %s", id)
			}
			if _, err := relativePath(file, r["path"].Line, "path", r["path"].Value); err != nil {
				return err
			}
			targets[id] = true
			s.counts.localChanges += len(r["changes"].Content)
		}
	}
	s.counts.inheritedRules = len(targets)
	return nil
}
