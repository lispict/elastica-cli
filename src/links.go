package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing/fstest"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	mdtext "github.com/yuin/goldmark/text"
)

// Record the closing bracket offset before the parser consumes the destination.
// Goldmark's AST alone retains the destination but not its source position.
type positionedParser struct {
	parser.InlineParser
	offset map[ast.Node]int
}

func (p *positionedParser) Parse(parent ast.Node, r mdtext.Reader, c parser.Context) ast.Node {
	_, seg := r.PeekLine()
	n := p.InlineParser.Parse(parent, r, c)
	switch n.(type) {
	case *ast.Link, *ast.Image:
		p.offset[n] = seg.Start
	}
	return n
}

func (p *positionedParser) CloseBlock(parent ast.Node, r mdtext.Reader, c parser.Context) {
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, r, c)
}

type ref struct {
	offset      int
	raw         string
	unsupported bool
	typed       bool
}

type page struct {
	refs     []ref
	headings map[string]int
}

var markup = regexp.MustCompile(`(?i)\b(href|src|srcset|action)\s*=`)
var plainID = regexp.MustCompile(`^# [^\n]+\r?\n\s*ID: ([^\s]+)`)

func slug(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || r == '-' || r == '_':
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

func parseMarkdown(body []byte) (ast.Node, parser.Context, *positionedParser) {
	ip := parser.DefaultInlineParsers()
	lp := &positionedParser{parser.NewLinkParser(), map[ast.Node]int{}}
	for i, v := range ip {
		if v.Value == lp.InlineParser {
			ip[i].Value = lp
		}
	}
	md := parser.NewParser(parser.WithBlockParsers(parser.DefaultBlockParsers()...), parser.WithInlineParsers(ip...), parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...))
	ctx := parser.NewContext()
	tree := md.Parse(mdtext.NewReader(body), parser.WithContext(ctx))
	return tree, ctx, lp
}

func parsePage(data []byte) page {
	start := 0
	if b := delimiter.FindAllIndex(data, 2); len(b) == 2 && b[0][0] == 0 {
		start = b[1][1]
	}
	body := data[start:]
	tree, ctx, lp := parseMarkdown(body)
	pg := page{headings: map[string]int{}}
	html := func(off int, b []byte) {
		for _, m := range markup.FindAllIndex(b, -1) {
			value := bytes.TrimLeft(b[m[1]:], " \t\r\n\"'")
			if bytes.HasPrefix(value, []byte("https://")) || bytes.HasPrefix(value, []byte("http://")) || bytes.HasPrefix(value, []byte("mailto:")) {
				continue
			}
			pg.refs = append(pg.refs, ref{offset: off + start + m[0], unsupported: true})
		}
	}
	ast.Walk(tree, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if !enter {
			return ast.WalkContinue, nil
		}
		var dest []byte
		image, typed := false, false
		switch v := n.(type) {
		case *ast.Heading:
			pg.headings[slug(string(v.Text(body)))]++
		case *ast.RawHTML:
			html(v.Segments.At(0).Start, v.Segments.Value(body))
		case *ast.HTMLBlock:
			if v.Lines().Len() > 0 {
				html(v.Lines().At(0).Start, v.Lines().Value(body))
			}
		case *ast.Link:
			dest = v.Destination
			typed = relationTitle.Match(v.Title)
		case *ast.Image:
			dest = v.Destination
			image = true
		default:
			return ast.WalkContinue, nil
		}
		if len(dest) > 0 {
			off := lp.offset[n]
			inline := bytes.HasPrefix(body[off:], []byte("]("))
			if inline {
				off += 2
				for off < len(body) && bytes.IndexByte([]byte(" \t\r\n"), body[off]) >= 0 {
					off++
				}
				if off < len(body) && body[off] == '<' {
					off++
				}
				inline = bytes.HasPrefix(body[off:], dest)
			}
			pg.refs = append(pg.refs, ref{offset: start + off, raw: string(dest), unsupported: image || !inline, typed: typed})
		}
		return ast.WalkContinue, nil
	})
	// Even unused reference definitions can become stale after a move.
	for _, def := range ctx.References() {
		dest := def.Destination()
		if len(dest) == 0 {
			continue
		}
		off := bytes.Index(body, append(append([]byte("["), def.Label()...), []byte("]:")...))
		if off < 0 {
			off = max(0, bytes.Index(body, dest))
		}
		pg.refs = append(pg.refs, ref{offset: start + off, raw: string(dest), unsupported: true})
	}
	slices.SortFunc(pg.refs, func(a, b ref) int {
		if a.offset == b.offset {
			return strings.Compare(a.raw, b.raw)
		}
		return a.offset - b.offset
	})
	return pg
}

func locate(file string, data []byte, offset int) position {
	prefix := data[:offset]
	return position{Location{file, bytes.Count(prefix, []byte("\n")) + 1}, utf8.RuneCount(prefix[bytes.LastIndexByte(prefix, '\n')+1:]) + 1}
}

func move(name, from, to string) string {
	if name == from {
		return to
	}
	return name
}

func relative(src, dst, raw string) (string, error) {
	r, e := filepath.Rel(path.Dir(src), dst)
	if e != nil {
		return "", e
	}
	r = filepath.ToSlash(r)
	var b strings.Builder
	for _, c := range r {
		if strings.ContainsRune(" #%?()<>\\\"&:", c) || unicode.IsSpace(c) || unicode.IsControl(c) {
			for _, v := range []byte(string(c)) {
				fmt.Fprintf(&b, "%%%02X", v)
			}
		} else {
			b.WriteRune(c)
		}
	}
	if strings.HasSuffix(raw, "/") {
		b.WriteByte('/')
	}
	return b.String(), nil
}

func (p *preview) links(s *snapshot, files, next fstest.MapFS, from, to string) ([]change, map[string][]string) {
	pages := map[string]page{}
	index := map[string]string{}
	for id, loc := range s.reg.ids {
		if link, ok := s.radices[id]; ok {
			_, section, _ := strings.Cut(link, "#")
			index[loc.File+"#"+slug(section)] = id
		} else if _, spec := s.graph.Definitions[id]; !spec && markdown(loc.File) {
			index[loc.File] = id
		}
	}
	for anchor, id := range s.specAnchors {
		ref := anchor.file
		if anchor.fragment != "" {
			ref += "#" + anchor.fragment
		}
		index[ref] = id
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if !markdown(name) || files[name].Mode.IsDir() {
			continue
		}
		data := files[name].Data
		if !utf8.Valid(data) {
			p.block("links", "INVALID_UTF8", name, at(name, 0))
			continue
		}
		pages[name] = parsePage(data)
		if m := plainID.FindSubmatch(data); m != nil {
			id := string(m[1])
			if err := s.reg.register(id, Location{name, bytes.Count(data[:bytes.Index(data, []byte("ID: "))], []byte("\n")) + 1}); err != nil {
				p.invalid("links", err)
			}
			index[name] = id
		}
	}
	var changes []change
	targets := map[string][]string{}
	for _, name := range slices.Sorted(maps.Keys(pages)) {
		data := files[name].Data
		src := move(name, from, to)
		frozen := name != from && strings.HasPrefix(name, path.Join(s.docs, "archive")+"/")
		var buf bytes.Buffer
		last := 0
		for _, r := range pages[name].refs {
			pos := locate(name, data, r.offset)
			raw := r.raw
			u, err := url.Parse(raw)
			if err == nil && (u.IsAbs() || u.Host != "") {
				continue
			}
			if raw == "" || err != nil || strings.HasPrefix(raw, "/") || strings.ContainsAny(raw, "\\&") {
				p.block("links", "UNRESOLVED_LINK", "unsupported destination or HTML: "+raw, pos)
				continue
			}
			dst := name
			if u.Path != "" {
				dst = path.Join(path.Dir(name), u.Path)
			}
			// A relative link to a sibling project cannot name either
			// endpoint of this local move. A link in the moving document
			// still needs verification because its relative path will change.
			if name != from && (dst == ".." || strings.HasPrefix(dst, "../")) {
				continue
			}
			info, err := fs.Stat(files, dst)
			if err != nil || !fs.ValidPath(dst) || strings.HasSuffix(u.Path, "/") && !info.IsDir() || u.Fragment != "" && pages[dst].headings[u.Fragment] != 1 {
				// Existing archives are evidence, not a maintenance target.
				// Ignore a stale link only if its paths show the move cannot affect it.
				if frozen && dst != from && dst != to {
					continue
				}
				p.block("links", "UNRESOLVED_LINK", raw, pos)
				continue
			}
			target := move(dst, from, to)
			id := index[dst+"#"+u.Fragment]
			if id == "" {
				id = index[dst]
			}
			if frozen && target != dst {
				const code = "ARCHIVE_LINK_CHANGE"
				if r.unsupported || r.typed || id != p.ID {
					p.block("links", code, "existing archive links are not rewritten: "+raw, pos)
				} else {
					// This exact incoming link is left pointing at the old
					// location. Exclude it from the equivalence check; the
					// second pass ignores it as an unrelated stale link.
					p.Warnings = append(p.Warnings, archiveWarning{code, pos, id, target})
				}
				continue
			}
			targets[src] = append(targets[src], target+"\x00"+u.Fragment+"\x00"+id)
			if u.Path == "" || src == name && target == dst {
				continue
			}
			if r.unsupported {
				p.block("links", "UNSUPPORTED_LINK", raw, pos)
				continue
			}
			if path.Join(path.Dir(src), u.Path) == target {
				continue
			}
			suffix := ""
			if i := strings.IndexAny(raw, "?#"); i >= 0 {
				suffix = raw[i:]
			}
			after, e := relative(src, target, u.Path)
			if e != nil {
				p.block("links", "UNRESOLVED_LINK", raw, pos)
				continue
			}
			after += suffix
			c := change{name, pos.Line, pos.Column, raw, after, nil, target}
			if id != "" {
				c.TargetID = &id
			}
			changes = append(changes, c)
			buf.Write(data[last:r.offset])
			buf.WriteString(after)
			last = r.offset + len(raw)
		}
		if last > 0 {
			buf.Write(data[last:])
			next[name] = &fstest.MapFile{Data: buf.Bytes()}
		}
	}
	return changes, targets
}
