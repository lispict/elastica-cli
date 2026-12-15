package main

import (
	"bytes"
	"io/fs"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	"go.yaml.in/yaml/v3"
)

// A heading in one snapshot resolves to the ID of its containing specification.
type specAnchor struct{ file, fragment string }

type specLink struct {
	edge        Edge
	destination string
}

var relationTitle = regexp.MustCompile(`^([[:alnum:]_-]+):([^\s:]+)$`)

// readSpecs supports legacy front matter and current level-two sections.
func readSpecs(root fs.FS, file string, headings map[specAnchor]string) ([]document, []specLink, error) {
	data, err := readRegular(root, file)
	if err != nil {
		return nil, nil, err
	}
	legacy := delimiter.FindIndex(data)
	if legacy != nil && legacy[0] == 0 {
		d, err := readDoc(root, file)
		if err != nil {
			return nil, nil, err
		}
		if id := d.fields["id"]; id != nil {
			headings[specAnchor{file, ""}] = id.Value
			for anchor := range parsePage(data).headings {
				headings[specAnchor{file, anchor}] = id.Value
			}
		}
		return []document{d}, nil, nil
	}
	tree, _, lp := parseMarkdown(data)
	var docs []document
	var links []specLink
	var active string
	slugCounts := map[string]int{}
	usedSlugs := map[string]bool{}
	anchors := func(n ast.Node) {
		h, ok := n.(*ast.Heading)
		if !ok {
			return
		}
		base := slug(string(h.Text(data)))
		at := base
		for usedSlugs[at] {
			slugCounts[base]++
			at = base + "-" + strconv.Itoa(slugCounts[base])
		}
		usedSlugs[at] = true
		if active != "" {
			headings[specAnchor{file, at}] = active
		}
	}
	var firstDefinition *ast.FencedCodeBlock
	for block := tree.FirstChild(); block != nil; block = block.NextSibling() {
		if h, ok := block.(*ast.Heading); ok && h.Level <= 2 {
			active = ""
			firstDefinition = nil
			if f, ok := block.NextSibling().(*ast.FencedCodeBlock); h.Level == 2 && ok && string(f.Language(data)) == "yaml" {
				n, err := specDefinition(file, data, h, f)
				if err != nil {
					return nil, nil, err
				}
				if len(docs) == 0 {
					title, _ := tree.FirstChild().(*ast.Heading)
					if title == nil || title.Level != 1 || string(title.Text(data)) != strings.TrimSuffix(path.Base(file), path.Ext(file)) {
						return nil, nil, problem("INVALID_SPEC_TITLE", Location{file, 1}, "expected a level-one heading matching the file name")
					}
				}
				meta := fields(n)
				id, err := text(file, "id", meta["id"])
				if err != nil {
					return nil, nil, err
				}
				docs = append(docs, document{node: n, file: file, fields: meta})
				active = id
				firstDefinition = f
			}
		}
		if f, ok := block.(*ast.FencedCodeBlock); ok && active != "" && f != firstDefinition && string(f.Language(data)) == "yaml" {
			// A subsequent YAML example is permitted, but not a second ID.
			var example yaml.Node
			if err := yaml.Unmarshal(f.Lines().Value(data), &example); err == nil && len(example.Content) == 1 && example.Content[0].Kind == yaml.MappingNode && fields(example.Content[0])["id"] != nil {
				at := locate(file, data, f.Lines().At(0).Start).Location
				return nil, nil, problem("MULTIPLE_SPEC_DEFINITIONS", at, "one definition allowed per specification section")
			}
		}
		ast.Walk(block, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
			if !enter {
				return ast.WalkContinue, nil
			}
			anchors(n)
			link, ok := n.(*ast.Link)
			if active == "" || !ok {
				return ast.WalkContinue, nil
			}
			title := relationTitle.FindStringSubmatch(string(link.Title))
			if title == nil {
				return ast.WalkContinue, nil
			}
			off, found := lp.offset[n]
			if !found && block.Lines().Len() > 0 {
				off = block.Lines().At(0).Start
			}
			at := locate(file, data, off).Location
			links = append(links, specLink{Edge{Source: active, Type: title[1], Target: title[2], Location: at, typeLine: at.Line}, string(link.Destination)})
			return ast.WalkContinue, nil
		})
	}
	return docs, links, nil
}

func specDefinition(file string, data []byte, h *ast.Heading, f *ast.FencedCodeBlock) (*yaml.Node, error) {
	if f.Lines().Len() == 0 {
		at := Location{File: file}
		if h.Lines().Len() > 0 {
			at = locate(file, data, h.Lines().At(0).Start).Location
		}
		return nil, problem("INVALID_YAML", at, "empty specification definition")
	}
	start := f.Lines().At(0).Start
	padding := bytes.Repeat([]byte{'\n'}, bytes.Count(data[:start], []byte{'\n'}))
	n, err := decodeYAML(file, append(padding, f.Lines().Value(data)...))
	if err != nil {
		return nil, err
	}
	if n.Kind != yaml.MappingNode {
		return nil, problem("INVALID_TYPE", where(file, n), "expected specification mapping")
	}
	return n, nil
}

// Resolve IDs and endpoint kinds first; a missing or wrong-kind ID is
// reported even when the typed link's destination is stale.
func verifySpecLinks(links []specLink, headings map[specAnchor]string) error {
	for _, l := range links {
		u, err := url.Parse(l.destination)
		var actual string
		if err == nil && !u.IsAbs() && u.Host == "" && u.RawQuery == "" && !strings.HasPrefix(u.Path, "/") && !strings.Contains(u.Path, "\\") {
			file := l.edge.File
			if u.Path != "" {
				file = path.Join(path.Dir(file), u.Path)
			}
			actual = headings[specAnchor{file, u.Fragment}]
		}
		if actual != l.edge.Target {
			d := problem("LINK_TARGET_MISMATCH", l.edge.Location, "link %q does not identify %s", l.destination, l.edge.Target)
			if actual != "" {
				d.Message += " (found " + actual + ")"
			}
			d.Edge = &l.edge
			return d
		}
	}
	return nil
}
