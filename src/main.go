// Inspect a project snapshot or install the development rules.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/signal"
	"path"
	"regexp"
	"strings"
	"syscall"

	"go.yaml.in/yaml/v3"
)

type Location struct {
	File string `json:"file"`
	Line int    `json:"line"`
}

type Diagnostic struct {
	previous *Location // Original definition for duplicate-ID diagnostics.
	Code     string    `json:"code"`
	Location
	Message    string        `json:"message"`
	Edge       *Edge         `json:"edge,omitempty"`
	Additional []*Diagnostic `json:"additional,omitempty"`
}

func (d *Diagnostic) Error() string { return fmt.Sprintf("%s:%d: %s", d.File, d.Line, d.Message) }

func problem(code string, loc Location, format string, args ...any) *Diagnostic {
	return &Diagnostic{Code: code, Location: loc, Message: fmt.Sprintf(format, args...)}
}

type Edge struct {
	typeLine int
	Source   string `json:"source"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	Location
}

type Graph struct {
	warnings    []*Diagnostic
	Definitions map[string]Location `json:"definitions"`
	Edges       []Edge              `json:"edges"`
}

type document struct {
	node   *yaml.Node
	file   string
	fields map[string]*yaml.Node
	body   string
}

var delimiter = regexp.MustCompile("(?m)^---\\r?$")

// ioProblem classifies a file system error. A path that leaves the project
// root is reported separately from an ordinary read failure.
func ioProblem(file string, err error) *Diagnostic {
	if strings.Contains(err.Error(), "escapes") {
		return problem("OUTSIDE_PROJECT", Location{file, 0}, "%v", err)
	}
	return problem("READ_ERROR", Location{file, 0}, "%v", err)
}

func readYAML(root fs.FS, file string, markdown bool) (*yaml.Node, error) {
	node, _, err := readYAMLBody(root, file, markdown)
	return node, err
}

// readYAMLBody also returns the text after the closing --- line of a Markdown file.
func readYAMLBody(root fs.FS, file string, markdown bool) (*yaml.Node, string, error) {
	b, err := readRegular(root, file)
	if err != nil {
		return nil, "", err
	}
	var body string
	if markdown {
		bounds := delimiter.FindAllIndex(b, 2)
		if len(bounds) != 2 || bounds[0][0] != 0 {
			return nil, "", problem("INVALID_FRONT_MATTER", Location{file, 1}, "expected YAML between --- lines")
		}
		body = string(b[bounds[1][1]:])
		b = b[:bounds[1][0]]
	}
	node, err := decodeYAML(file, b)
	return node, body, err
}

func readRegular(root fs.FS, file string) ([]byte, error) {
	f, err := root.Open(file)
	if err != nil {
		return nil, ioProblem(file, err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, ioProblem(file, err)
	}
	if !info.Mode().IsRegular() {
		return nil, problem("READ_ERROR", Location{file, 0}, "expected regular file")
	}
	b, err := io.ReadAll(f)
	if err != nil {
		return nil, ioProblem(file, err)
	}
	return b, nil
}

func decodeYAML(file string, b []byte) (*yaml.Node, error) {
	var tree yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(b))
	if err := dec.Decode(&tree); err != nil {
		return nil, problem("INVALID_YAML", Location{file, 0}, "%v", err)
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, problem("INVALID_YAML", Location{file, 0}, "expected one YAML document")
	}
	if len(tree.Content) != 1 {
		return nil, problem("INVALID_YAML", Location{file, 1}, "missing YAML document")
	}
	node := tree.Content[0]
	if err := validateKeys(file, node); err != nil {
		return nil, err
	}
	return node, nil
}

func readDoc(root fs.FS, file string) (document, error) {
	node, body, err := readYAMLBody(root, file, true)
	if err != nil {
		return document{}, err
	}
	if node.Kind != yaml.MappingNode {
		return document{}, problem("INVALID_TYPE", Location{file, node.Line}, "expected mapping")
	}
	return document{node, file, fields(node), body}, nil
}

// yaml.Node preserves positions but does not reject duplicate keys on its own.
func validateKeys(file string, n *yaml.Node) error {
	if n.Kind == yaml.AliasNode || n.Anchor != "" {
		return problem("INVALID_YAML", Location{file, n.Line}, "anchors and aliases are unsupported")
	}
	if n.Kind == yaml.MappingNode {
		seen := map[string]int{}
		for i := 0; i < len(n.Content); i += 2 {
			k := n.Content[i]
			if k.Kind != yaml.ScalarNode || k.ShortTag() != "!!str" {
				return problem("INVALID_TYPE", Location{file, k.Line}, "expected text key")
			}
			if prev, ok := seen[k.Value]; ok {
				return problem("DUPLICATE_KEY", Location{file, k.Line}, "%s first defined at line %d", k.Value, prev)
			}
			seen[k.Value] = k.Line
		}
	}
	for _, child := range n.Content {
		if err := validateKeys(file, child); err != nil {
			return err
		}
	}
	return nil
}

func fields(n *yaml.Node) map[string]*yaml.Node {
	out := map[string]*yaml.Node{}
	for i := 0; i < len(n.Content); i += 2 {
		out[n.Content[i].Value] = n.Content[i+1]
	}
	return out
}

func text(file, key string, n *yaml.Node) (string, error) {
	if n == nil {
		return "", problem("MISSING_FIELD", Location{file, 0}, "missing %s", key)
	}
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" || strings.TrimSpace(n.Value) == "" {
		return "", problem("INVALID_TYPE", Location{file, n.Line}, "%s must be non-empty text", key)
	}
	// Psych treats these plain scalars as booleans. Require explicit text.
	if n.Style == 0 {
		switch n.Value {
		case "yes", "Yes", "YES", "no", "No", "NO", "on", "On", "ON", "off", "Off", "OFF":
			return "", problem("INVALID_TYPE", Location{file, n.Line}, "quote %s to use %q as text", key, n.Value)
		}
	}
	return n.Value, nil
}

// header checks the fields every PROJECT.md needs before any path is used.
func (d document) header() error {
	if n := d.fields["format_version"]; n != nil && (n.ShortTag() != "!!int" || n.Value != "1") {
		return problem("UNSUPPORTED_VERSION", Location{d.file, n.Line}, "expected format_version 1")
	}
	for _, key := range []string{"id", "kind", "name", "language"} {
		if _, err := text(d.file, key, d.fields[key]); err != nil {
			return err
		}
	}
	if kind := d.fields["kind"]; kind.Value != "project" {
		return problem("INVALID_PROJECT", Location{d.file, kind.Line}, "expected project")
	}
	return nil
}

var driveLetter = regexp.MustCompile(`^[A-Za-z]:`)

// relativePath rejects absolute, drive-letter, backslash and parent-directory paths.
func relativePath(file string, line int, field, p string) (string, error) {
	invalid := strings.HasPrefix(p, "/") || strings.Contains(p, `\`) || driveLetter.MatchString(p)
	for _, part := range strings.Split(p, "/") {
		invalid = invalid || part == ".."
	}
	if invalid {
		return "", problem("INVALID_PATH", Location{file, line}, "invalid %s %q", field, p)
	}
	return path.Clean(p), nil
}

// pathSetting reads one entry of paths, falling back to its name when omitted.
func (d document) pathSetting(key string) (string, error) {
	paths := d.fields["paths"]
	if paths == nil {
		return key, nil
	}
	if paths.Kind != yaml.MappingNode {
		return "", problem("INVALID_TYPE", Location{d.file, paths.Line}, "expected paths mapping")
	}
	n := fields(paths)[key]
	if n == nil {
		return key, nil
	}
	name, err := text(d.file, "paths."+key, n)
	if err != nil {
		return "", err
	}
	return relativePath(d.file, n.Line, "paths."+key, name)
}

func (d document) docsPath() (string, error) {
	if err := d.header(); err != nil {
		return "", err
	}
	return d.pathSetting("docs")
}

func (g *Graph) add(d document) error {
	n := d.fields["id"]
	id, err := text(d.file, "id", n)
	if err != nil {
		return err
	}
	loc := Location{d.file, n.Line}
	if prev, ok := g.Definitions[id]; ok {
		return problem("DUPLICATE_ID", loc, "%s first defined at %s:%d", id, prev.File, prev.Line)
	}
	g.Definitions[id] = loc
	rels := d.fields["relationships"]
	if rels == nil {
		return nil
	}
	if rels.Kind != yaml.SequenceNode {
		return problem("INVALID_TYPE", Location{d.file, rels.Line}, "expected relationships list")
	}
	for _, item := range rels.Content {
		if item.Kind != yaml.MappingNode {
			return problem("INVALID_TYPE", Location{d.file, item.Line}, "expected relationship mapping")
		}
		row := fields(item)
		typ, err := text(d.file, "type", row["type"])
		if err != nil {
			return err
		}
		target, err := text(d.file, "target", row["target"])
		if err != nil {
			return err
		}
		g.Edges = append(g.Edges, Edge{Source: id, Type: typ, Target: target, Location: where(d.file, row["target"]), typeLine: row["type"].Line})
	}
	return nil
}

// loadSpecs reads every specification, registers its ID and resolves relations.
func (s *snapshot) loadSpecs() error {
	specs := path.Join(s.docs, "specs")
	groups, err := fs.ReadDir(s.root, specs)
	if err != nil {
		return ioProblem(specs, err)
	}
	g := &Graph{Definitions: map[string]Location{}, Edges: []Edge{}}
	s.graph, s.kinds = g, map[string]string{}
	s.specAnchors = map[specAnchor]string{}
	headings := s.specAnchors
	var references []specLink
	for _, group := range groups {
		dir := path.Join(specs, group.Name())
		if group.Type()&fs.ModeSymlink != 0 {
			return problem("INVALID_PATH", Location{dir, 0}, "symlinked group")
		}
		if !group.IsDir() || strings.HasPrefix(group.Name(), ".") {
			continue
		}
		files, err := fs.ReadDir(s.root, dir)
		if err != nil {
			return ioProblem(dir, err)
		}
		for _, file := range files {
			if path.Ext(file.Name()) != ".md" || strings.HasPrefix(file.Name(), ".") {
				continue
			}
			name := path.Join(dir, file.Name())
			docs, links, err := readSpecs(s.root, name, headings)
			if err != nil {
				return err
			}
			if len(docs) == 0 && s.model.records["solum"] == nil {
				return problem("INVALID_FRONT_MATTER", Location{name, 1}, "expected specification front matter or a section definition")
			}
			for _, d := range docs {
				if err := s.model.element(d); err != nil {
					return err
				}
				if err := s.register(d, "id"); err != nil {
					return err
				}
				if err := g.add(d); err != nil {
					return err
				}
				s.kinds[d.fields["id"].Value] = d.fields["kind"].Value
			}
			for _, link := range links {
				g.Edges = append(g.Edges, link.edge)
			}
			references = append(references, links...)
		}
	}
	if len(g.Definitions) == 0 {
		return problem("NO_SPECS", Location{specs, 0}, "no specifications")
	}
	// Resolve only after all files have been read, including forward references.
	if err := s.model.resolve(g, s.kinds, s.reg.retired); err != nil {
		return err
	}
	return verifySpecLinks(references, headings)
}

// register records the ID held in a document's field in the project-wide registry.
func (s *snapshot) register(d document, field string) error {
	n := d.fields[field]
	id, err := text(d.file, field, n)
	if err != nil {
		return err
	}
	return s.reg.register(id, Location{d.file, n.Line})
}

// load validates the specification model only: IDs, kinds and relations.
func load(root fs.FS) (*Graph, error) {
	s, err := newSnapshot(root, false)
	if err != nil {
		return nil, err
	}
	return s.graph, nil
}

func check(dir string, details bool, stdout io.Writer) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	graph, err := load(root.FS())
	if err != nil {
		return err
	}
	result := map[string]any{"scope": "spec_model", "specs": len(graph.Definitions), "relations": len(graph.Edges)}
	if len(graph.warnings) > 0 {
		result["warnings"] = graph.warnings
	}
	if details {
		result["graph"] = graph
	}
	return json.NewEncoder(stdout).Encode(result)
}

const archiveUsage = `Usage: ela archive ISSUE_ID --dry-run [--json]
Run from the target Git repository root. The required --dry-run never
moves or edits files. Use --json after --dry-run for JSON output.
Help: ela archive -h | --help`

const usage = `Usage:
  ela check ROOT [--project | --details]
  ela issues ROOT
  ela history ROOT ID
  ela review ROOT ISSUE KEY REVISION
  ela archive ISSUE_ID --dry-run [--json]
  ela init --from SOURCE [--revision FULL_SHA]
  ela -h | --help
  ela archive -h | --help
  ela init -h | --help

Choose an operation first. Read operations return JSON.
check defaults to the specification model. --project checks the whole
project; --details adds the graph to the specification-model result.
Archive dry runs use the current Git repository root and display text
unless --json follows --dry-run.
Init creates elastica/ and PROJECT.md in the current directory.

Examples:
  ela check . --details
  ela history /path/to/project SPEC_ID
  (cd /path/to/project && ela archive ISSUE_ID --dry-run --json)`

func isHelp(args []string) bool {
	return len(args) == 1 && (args[0] == "-h" || args[0] == "--help")
}

func writeHelp(stdout, stderr io.Writer, help string) int {
	if _, err := fmt.Fprintln(stdout, help); err != nil {
		return fail(stderr, err)
	}
	return 0
}

// resultWriter gives every output mode the same error and short-write check,
// including writers whose caller (such as json.Encoder) only checks the error.
type resultWriter struct{ io.Writer }

func (w resultWriter) Write(p []byte) (int, error) {
	n, err := w.Writer.Write(p)
	if err == nil && n != len(p) {
		err = io.ErrShortWrite
	}
	if err != nil {
		return n, fmt.Errorf("write stdout: %w", err)
	}
	return n, nil
}

func fail(stderr io.Writer, err error) int {
	d, ok := err.(*Diagnostic)
	if !ok {
		d = problem("IO_ERROR", Location{}, "%v", err)
	}
	json.NewEncoder(stderr).Encode(d)
	return 1
}

func run(args []string, stdout, stderr io.Writer) int {
	out := resultWriter{stdout}
	if isHelp(args) {
		return writeHelp(out, stderr, usage)
	}
	if len(args) > 0 && args[0] == "init" {
		return runInit(args[1:], out, stderr)
	}
	if len(args) > 0 && args[0] == "archive" {
		return archive(args[1:], out, stderr)
	}
	usageError := func() int {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if len(args) < 2 || args[1] == "" || strings.HasPrefix(args[1], "-") {
		return usageError()
	}
	command, rootPath := args[0], args[1]
	switch command {
	case "check":
		if len(args) == 3 && args[2] == "--project" {
			break
		}
		if len(args) != 2 && !(len(args) == 3 && args[2] == "--details") {
			return usageError()
		}
		if err := check(rootPath, len(args) == 3, out); err != nil {
			return fail(stderr, err)
		}
		return 0
	case "issues":
		if len(args) != 2 {
			return usageError()
		}
	case "history":
		if len(args) != 3 {
			return usageError()
		}
	case "review":
		if len(args) != 5 {
			return usageError()
		}
	default:
		return usageError()
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return fail(stderr, err)
	}
	defer root.Close()
	result, err := runProject(root.FS(), command, args[2:])
	if err != nil {
		return fail(stderr, err)
	}
	if _, err := out.Write(result); err != nil {
		return fail(stderr, err)
	}
	return 0
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "init" {
		// A closed pipe must reach the rollback path before we exit.
		signal.Ignore(syscall.SIGPIPE)
	}
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}
