package main

import (
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

type fieldRule struct {
	name, typ      string
	many, optional bool
}

type vocabulary map[string]bool

type relationRule struct {
	source, target vocabulary
}

type model struct {
	records                   map[string][]fieldRule
	kinds, domains, decisions vocabulary
	relations                 map[string]relationRule
	domainFile                string
	domainItems               []*yaml.Node
}

func vocabularyOf(file, key string, n *yaml.Node) (vocabulary, error) {
	if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return nil, problem("INVALID_VOCABULARY", where(file, n), "expected nonempty list for %s", key)
	}
	out := vocabulary{}
	for _, item := range n.Content {
		name, err := text(file, key, item)
		if err != nil {
			return nil, err
		}
		if out[name] {
			return nil, problem("INVALID_VOCABULARY", where(file, item), "duplicate %s: %s", key, name)
		}
		out[name] = true
	}
	return out, nil
}

func where(file string, n *yaml.Node) Location {
	if n == nil {
		return Location{file, 0}
	}
	return Location{file, n.Line}
}

// Read only the names and shape needed to bootstrap the self-describing records.
func namedRows(file, key string, n *yaml.Node) ([]*yaml.Node, error) {
	if n == nil || n.Kind != yaml.SequenceNode || len(n.Content) == 0 {
		return nil, problem("INVALID_MODEL", where(file, n), "expected nonempty %s", key)
	}
	seen := vocabulary{}
	for _, item := range n.Content {
		if item.Kind != yaml.MappingNode {
			return nil, problem("INVALID_MODEL", where(file, item), "expected mapping in %s", key)
		}
		name, err := text(file, "name", fields(item)["name"])
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, problem("INVALID_MODEL", where(file, item), "duplicate %s: %s", key, name)
		}
		seen[name] = true
	}
	return n.Content, nil
}

func boolean(file string, n *yaml.Node) (bool, error) {
	var v bool
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!bool" || n.Decode(&v) != nil {
		return false, problem("INVALID_TYPE", where(file, n), "expected boolean")
	}
	return v, nil
}

func (m *model) bootstrap(file string, records *yaml.Node) error {
	rows, err := namedRows(file, "records", records)
	if err != nil {
		return err
	}
	for _, row := range rows {
		name := fields(row)["name"].Value
		if name == "text" || name == "boolean" {
			return problem("INVALID_MODEL", where(file, row), "reserved type %s", name)
		}
		m.records[name] = nil
	}
	for _, name := range []string{"record", "field", "kind", "relation", "element", "edge"} {
		if _, ok := m.records[name]; !ok {
			return problem("INVALID_MODEL", where(file, records), "missing record %s", name)
		}
	}
	for _, row := range rows {
		record := fields(row)
		name := record["name"].Value
		items, err := namedRows(file, name+".fields", record["fields"])
		if err != nil {
			return err
		}
		for _, item := range items {
			f := fields(item)
			typ, err := text(file, "type", f["type"])
			if err != nil {
				return err
			}
			if _, ok := m.records[typ]; !ok && typ != "text" && typ != "boolean" {
				return problem("INVALID_MODEL", where(file, f["type"]), "unknown type %s", typ)
			}
			rule := fieldRule{name: f["name"].Value, typ: typ}
			if n := f["many"]; n != nil {
				rule.many, err = boolean(file, n)
				if err != nil {
					return err
				}
			}
			if n := f["optional"]; n != nil {
				rule.optional, err = boolean(file, n)
				if err != nil {
					return err
				}
			}
			m.records[name] = append(m.records[name], rule)
		}
	}
	for _, row := range rows {
		if err := m.validate(file, "record", "record", row); err != nil {
			return err
		}
	}
	return nil
}

// Recurse into the finite input, never through the type graph itself.
func (m *model) validate(file, key, typ string, n *yaml.Node) error {
	switch typ {
	case "text":
		_, err := text(file, key, n)
		return err
	case "boolean":
		_, err := boolean(file, n)
		return err
	}
	rules, defined := m.records[typ]
	if !defined {
		return problem("INVALID_MODEL", where(file, n), "the model defines no record %s", typ)
	}
	if n.Kind != yaml.MappingNode {
		return problem("INVALID_TYPE", where(file, n), "expected %s mapping", typ)
	}
	values := fields(n)
	for _, rule := range rules {
		child := values[rule.name]
		if child == nil {
			if rule.optional {
				continue
			}
			return problem("MISSING_FIELD", where(file, n), "missing %s.%s", typ, rule.name)
		}
		delete(values, rule.name)
		items := []*yaml.Node{child}
		if rule.many {
			if child.Kind != yaml.SequenceNode {
				return problem("INVALID_TYPE", where(file, child), "expected list for %s.%s", typ, rule.name)
			}
			items = child.Content
		}
		for _, item := range items {
			if err := m.validate(file, rule.name, rule.typ, item); err != nil {
				return err
			}
		}
	}
	for i := 0; i < len(n.Content); i += 2 {
		key := n.Content[i]
		if values[key.Value] != nil {
			return problem("UNKNOWN_FIELD", where(file, key), "unknown %s.%s", typ, key.Value)
		}
	}
	return nil
}

func loadModel(root fs.FS, docs string) (*model, error) {
	dir := path.Join(docs, "metamodel")
	file := path.Join(dir, "model.yaml")
	n, err := readYAML(root, file, false)
	if err != nil {
		return nil, err
	}
	if n.Kind != yaml.MappingNode {
		return nil, problem("INVALID_MODEL", where(file, n), "expected mapping")
	}
	sections := fields(n)
	if len(sections) != 4 || sections["records"] == nil || sections["kinds"] == nil || sections["relations"] == nil || sections["decisions"] == nil {
		return nil, problem("INVALID_MODEL", where(file, n), "expected records, kinds, relations and decisions")
	}
	m := &model{records: map[string][]fieldRule{}, kinds: vocabulary{}, relations: map[string]relationRule{}}
	if err = m.bootstrap(file, sections["records"]); err != nil {
		return nil, err
	}
	kinds, err := namedRows(file, "kinds", sections["kinds"])
	if err != nil {
		return nil, err
	}
	for _, row := range kinds {
		if err := m.validate(file, "kind", "kind", row); err != nil {
			return nil, err
		}
		m.kinds[fields(row)["name"].Value] = true
	}
	relations, err := namedRows(file, "relations", sections["relations"])
	if err != nil {
		return nil, err
	}
	for _, row := range relations {
		if err := m.validate(file, "relation", "relation", row); err != nil {
			return nil, err
		}
		r := fields(row)
		name := r["name"].Value
		var rule relationRule
		for _, side := range []string{"source", "target"} {
			allowed, err := vocabularyOf(file, name+"."+side, r[side])
			if err != nil {
				return nil, err
			}
			for _, item := range r[side].Content {
				if !m.kinds[item.Value] {
					return nil, problem("INVALID_MODEL", where(file, item), "unknown endpoint %s.%s: %s", name, side, item.Value)
				}
			}
			if side == "source" {
				rule.source = allowed
			} else {
				rule.target = allowed
			}
		}
		m.relations[name] = rule
	}
	m.decisions, err = vocabularyOf(file, "decisions", sections["decisions"])
	if err != nil {
		return nil, err
	}
	domainFile := path.Join(dir, "domains.yaml")
	domains, err := readYAML(root, domainFile, false)
	if err != nil {
		return nil, err
	}
	m.domains, err = vocabularyOf(domainFile, "domains", domains)
	if err != nil {
		return nil, err
	}
	m.domainFile, m.domainItems = domainFile, domains.Content
	return m, nil
}

func (m *model) element(d document) error {
	if err := m.validate(d.file, "element", "element", d.node); err != nil {
		return err
	}
	for _, item := range []struct {
		name, code string
		allowed    vocabulary
	}{
		{"kind", "UNKNOWN_KIND", m.kinds}, {"domain", "UNKNOWN_DOMAIN", m.domains}, {"decision", "UNKNOWN_DECISION", m.decisions},
	} {
		n := d.fields[item.name]
		value, err := text(d.file, item.name, n)
		if err != nil {
			return err
		}
		if !item.allowed[value] {
			return problem(item.code, where(d.file, n), "unknown %s %s", item.name, value)
		}
	}
	return nil
}

func (m *model) resolve(g *Graph, kinds map[string]string, retired map[string]bool) error {
	var first *Diagnostic
	seen := map[[3]string]Location{}
	unique := g.Edges[:0]
	for _, e := range g.Edges {
		rule, known := m.relations[e.Type]
		source, target := kinds[e.Source], kinds[e.Target]
		var code string
		switch {
		case !known:
			code = "UNKNOWN_RELATION"
		case target == "":
			code = "UNKNOWN_REFERENCE"
			if retired[e.Target] {
				code = "RETIRED_REFERENCE"
			}
		case !rule.source[source] || !rule.target[target]:
			code = "WRONG_ENDPOINT_KIND"
		default:
			key := [3]string{e.Source, e.Type, e.Target}
			if prev, ok := seen[key]; ok {
				d := problem("DUPLICATE_RELATION", e.Location, "first defined at %s:%d", prev.File, prev.Line)
				d.Edge = &e
				g.warnings = append(g.warnings, d)
			} else {
				seen[key] = e.Location
				unique = append(unique, e)
			}
			continue
		}
		d := problem(code, e.Location, "%s %s %s", e.Source, e.Type, e.Target)
		d.Edge = &e
		if code == "UNKNOWN_RELATION" {
			d.Line = e.typeLine
		}
		if code == "WRONG_ENDPOINT_KIND" {
			for _, endpoint := range []struct {
				role, actual string
				allowed      vocabulary
			}{{"source", source, rule.source}, {"target", target, rule.target}} {
				if !endpoint.allowed[endpoint.actual] {
					d.Message += " (" + endpoint.role + ": expected " + strings.Join(slices.Sorted(maps.Keys(endpoint.allowed)), " or ") + ", actual " + endpoint.actual + ")"
				}
			}
		}
		if first == nil {
			first = d
		} else {
			first.Additional = append(first.Additional, d)
		}
	}
	g.Edges = unique
	if first != nil {
		return first
	}
	return nil
}

// The snapshot's own schema selects the rule layout, not the presence of files.
func (m *model) collection() string {
	if _, ok := m.records["solum"]; ok {
		return "solum"
	}
	return "habitat"
}

// requireFields confirms the input model declares the fields the project
// checks read, with the shape they expect. It reports a model problem instead
// of misreading documents.
func (m *model) requireFields(file string) error {
	for _, want := range []struct {
		record, name, typ string
		many              bool
	}{
		{"element", "id", "text", false}, {"element", "kind", "text", false},
		{"issue", "id", "text", false}, {"issue", "status", "text", false}, {"issue", "targets", "text", true},
		{"issue", "decisions", "issue_decision", true}, {"issue", "retirements", "retirement", true},
		{"issue_decision", "key", "text", false}, {"issue_decision", "targets", "text", true},
		{"issue_decision", "revision", "text", false}, {"issue_decision", "scope", "text", false},
		{"issue_decision", "outcome", "text", false},
		{"retirement", "id", "text", false}, {"retirement", "retired_at", "text", false},
		{"retirement", "revision", "text", false}, {"retirement", "replaced_by", "text", true},
		{m.collection(), "id", "text", false}, {m.collection(), "uses", "text", true},
		{"radix_reference", "id", "text", false}, {"radix_reference", "section", "text", false},
		{"radix_reference", "specs", "text", true},
		{"rule_source", "revision", "text", false}, {"rule_source", "rules", "inherited_rule", true},
		{"inherited_rule", "target", "text", false}, {"inherited_rule", "path", "text", false},
		{"inherited_rule", "changes", "local_change", true},
	} {
		// Keep the legacy schema strict; current rule references can be unmapped.
		mayOmit := want.record == "issue" && (want.name == "decisions" || want.name == "retirements")
		if want.record == "radix_reference" && want.name == "specs" && m.collection() == "solum" {
			mayOmit = true
		}
		found := false
		for _, rule := range m.records[want.record] {
			if rule.name == want.name && rule.typ == want.typ && rule.many == want.many && (!rule.optional || mayOmit) {
				found = true
			}
		}
		if !found {
			return problem("INVALID_MODEL", Location{file, 0}, "record %s must declare field %s (%s, many=%v, required by reader=%v)", want.record, want.name, want.typ, want.many, !mayOmit)
		}
	}
	return nil
}
