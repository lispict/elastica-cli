package main

// Read modes and JSON output. The output is written by hand so that it is
// byte-for-byte what Ruby's JSON.generate produces for shared data: keys in
// source order, no HTML escaping, UTF-8 left as is.

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"
)

func writeString(b *bytes.Buffer, s string) {
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		case '\b':
			b.WriteString(`\b`)
		case '\f':
			b.WriteString(`\f`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\t':
			b.WriteString(`\t`)
		default:
			if r < 0x20 {
				fmt.Fprintf(b, `\u%04x`, r)
			} else {
				b.WriteRune(r)
			}
		}
	}
	b.WriteByte('"')
}

func writeStrings(b *bytes.Buffer, items []string) {
	b.WriteByte('[')
	for i, item := range items {
		if i > 0 {
			b.WriteByte(',')
		}
		writeString(b, item)
	}
	b.WriteByte(']')
}

// writeNode writes a validated YAML value. Mappings keep their file order.
func writeNode(b *bytes.Buffer, n *yaml.Node) {
	switch n.Kind {
	case yaml.MappingNode:
		b.WriteByte('{')
		for i := 0; i < len(n.Content); i += 2 {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, n.Content[i].Value)
			b.WriteByte(':')
			writeNode(b, n.Content[i+1])
		}
		b.WriteByte('}')
	case yaml.SequenceNode:
		b.WriteByte('[')
		for i, item := range n.Content {
			if i > 0 {
				b.WriteByte(',')
			}
			writeNode(b, item)
		}
		b.WriteByte(']')
	default:
		if n.ShortTag() == "!!bool" {
			// YAML accepts True and FALSE, but JSON requires lowercase.
			b.WriteString(strings.ToLower(n.Value))
		} else {
			writeString(b, n.Value)
		}
	}
}

func (s *snapshot) countsJSON() []byte {
	c := s.counts
	var b bytes.Buffer
	for i, item := range []struct {
		name string
		n    int
	}{{"specs", c.specs}, {"relations", c.relations}, {"issues", c.issues}, {"decisions", c.decisions},
		{"radix_references", c.radixReferences}, {"radices", c.radices}, {s.model.collection() + "s", c.habitats},
		{"uses", c.uses}, {"inherited_rules", c.inheritedRules}, {"local_changes", c.localChanges}} {
		if i == 0 {
			b.WriteByte('{')
		} else {
			b.WriteByte(',')
		}
		writeString(&b, item.name)
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(item.n))
	}
	b.WriteString("}\n")
	return b.Bytes()
}

// history returns the issues that concern target (the issue itself or one of
// its targets); with no target it returns the issues that are not closed.
// Archived issues are included in the first form only.
func (s *snapshot) history(target string, all bool) []*issue {
	var out []*issue
	for _, row := range s.issues {
		switch {
		case !all && row.status != "closed":
			out = append(out, row)
		case all && (row.id == target || contains(row.targets, target)):
			out = append(out, row)
		}
	}
	return out
}

func issuesJSON(rows []*issue) []byte {
	var b bytes.Buffer
	b.WriteByte('[')
	for i, row := range rows {
		if i > 0 {
			b.WriteByte(',')
		}
		var one bytes.Buffer
		writeNode(&one, row.node)
		one.Truncate(one.Len() - 1) // drop the closing brace to append "path"
		b.Write(one.Bytes())
		b.WriteString(`,"path":`)
		writeString(&b, row.path)
		b.WriteByte('}')
	}
	b.WriteString("]\n")
	return b.Bytes()
}

// review returns the range a decision accepted at exactly this revision covers.
func (s *snapshot) review(issueID, key, revision string) ([]byte, error) {
	row := s.issueByID[issueID]
	if row == nil {
		return nil, problem("UNKNOWN_ISSUE", Location{}, "unknown issue %s", issueID)
	}
	var item *decision
	for i := range row.decisions {
		if row.decisions[i].key == key {
			item = &row.decisions[i]
		}
	}
	loc := Location{row.path, 0}
	switch {
	case item == nil:
		return nil, problem("MISSING_DECISION", loc, "no decision %s in %s", key, issueID)
	case item.outcome != "accepted":
		return nil, problem("NOT_ACCEPTED", loc, "decision %s is %s", key, item.outcome)
	case item.revision != revision:
		return nil, problem("REVISION_MISMATCH", loc, "decision %s was accepted at %s", key, item.revision)
	}
	for _, id := range item.targets {
		if s.reg.retired[id] {
			return nil, problem("RETIRED_TARGET", loc, "decision %s covers retired %s", key, id)
		}
	}
	var b bytes.Buffer
	b.WriteString(`{"issue":`)
	writeString(&b, issueID)
	b.WriteString(`,"key":`)
	writeString(&b, key)
	b.WriteString(`,"revision":`)
	writeString(&b, revision)
	b.WriteString(`,"targets":`)
	writeStrings(&b, item.targets)
	b.WriteString(`,"scope":`)
	writeString(&b, item.scope)
	b.WriteString("}\n")
	return b.Bytes(), nil
}

// runProject checks the whole project and answers one read mode.
func runProject(root fs.FS, mode string, args []string) ([]byte, error) {
	s, err := newSnapshot(root, true)
	if err != nil {
		return nil, err
	}
	switch mode {
	case "issues":
		return issuesJSON(s.history("", false)), nil
	case "history":
		return issuesJSON(s.history(args[0], true)), nil
	case "review":
		return s.review(args[0], args[1], args[2])
	}
	counts := s.countsJSON()
	if len(s.graph.warnings) == 0 {
		return counts, nil
	}
	warnings, err := json.Marshal(s.graph.warnings)
	if err != nil {
		return nil, err
	}
	counts = append(counts[:len(counts)-2], `,"warnings":`...)
	counts = append(counts, warnings...)
	return append(counts, '}', '\n'), nil
}
