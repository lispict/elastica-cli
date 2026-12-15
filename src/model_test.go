package main

import (
	"strings"
	"testing"
	"testing/fstest"
)

const schemaPath = "docs/metamodel/model.yaml"
const domainPath = "docs/metamodel/domains.yaml"

const schema = `records:
- name: record
  fields:
  - {name: name, type: text}
  - {name: fields, type: field, many: true}
- name: field
  fields:
  - {name: name, type: text}
  - {name: type, type: text}
  - {name: many, type: boolean, optional: true}
  - {name: optional, type: boolean, optional: true}
- name: kind
  fields: [{name: name, type: text}]
- name: relation
  fields:
  - {name: name, type: text}
  - {name: source, type: text, many: true}
  - {name: target, type: text, many: true}
- name: element
  fields:
  - {name: id, type: text}
  - {name: kind, type: text}
  - {name: domain, type: text}
  - {name: decision, type: text}
  - {name: relationships, type: edge, many: true, optional: true}
- name: edge
  fields: [{name: type, type: text}, {name: target, type: text}]
kinds: [{name: actor}, {name: item}]
relations: [{name: reads, source: [actor], target: [item]}]
decisions: [draft]
`

func spec(front, kind string) *fstest.MapFile {
	return md(front + "\nkind: " + kind + "\ndomain: demo\ndecision: draft")
}

func expect(t *testing.T, f fstest.MapFS, code string) *Diagnostic {
	t.Helper()
	g, err := load(f)
	d, ok := err.(*Diagnostic)
	if !ok || g != nil || d.Code != code {
		t.Fatalf("want %s, got %#v", code, err)
	}
	return d
}

func TestInvalidModel(t *testing.T) {
	for _, tc := range []struct{ old, new, code string }{
		{"type: field", "type: absent", "INVALID_MODEL"},
		{"many: true", "many: 'true'", "INVALID_TYPE"},
		{"name: fields,", "extra: x, name: fields,", "UNKNOWN_FIELD"},
		{"source: [actor]", "source: [missing]", "INVALID_MODEL"},
		{"target: [item]", "target: []", "INVALID_VOCABULARY"},
		{"[draft]", "[draft, draft]", "INVALID_VOCABULARY"},
		{"name: item", "name: actor", "INVALID_MODEL"},
		{"name: domain", "name: decision", "INVALID_MODEL"},
		{"decisions:", "decisions: [x]\ndecisions:", "DUPLICATE_KEY"},
		{"[draft]", "[draft]\n---\nother: true", "INVALID_YAML"},
		{"- name: kind", "- name: text", "INVALID_MODEL"},
	} {
		t.Run(tc.new, func(t *testing.T) {
			f := fixture()
			f[schemaPath].Data = []byte(strings.Replace(schema, tc.old, tc.new, 1))
			d := expect(t, f, tc.code)
			if d.File != schemaPath {
				t.Fatal(d)
			}
		})
	}
}

func TestInputVocabulary(t *testing.T) {
	for _, tc := range []struct{ old, new, code string }{
		{"actor", "other", "UNKNOWN_KIND"},
		{"draft", "accepted", "UNKNOWN_DECISION"},
		{"demo", "other", "UNKNOWN_DOMAIN"},
		{"domain: demo", "other: demo", "MISSING_FIELD"},
		{"domain: demo", "domain: demo\nextra: x", "UNKNOWN_FIELD"},
		{"target: B", "target: B\n    extra: x", "UNKNOWN_FIELD"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			f := fixture()
			a := f["docs/specs/x/a.md"]
			a.Data = []byte(strings.Replace(string(a.Data), tc.old, tc.new, 1))
			expect(t, f, tc.code)
		})
	}
	f := fixture()
	f[domainPath].Data = []byte("[demo, demo]")
	expect(t, f, "INVALID_VOCABULARY")
	delete(f, domainPath)
	expect(t, f, "READ_ERROR")
}

func TestRulesChangeWithoutRebuild(t *testing.T) {
	f := fixture()
	f[schemaPath].Data = []byte(strings.Replace(schema, "source: [actor]", "source: [item]", 1))
	expect(t, f, "WRONG_ENDPOINT_KIND")
	f[schemaPath].Data = []byte(strings.Replace(schema, "target: [item]", "target: [actor]", 1))
	expect(t, f, "WRONG_ENDPOINT_KIND")
	f[schemaPath].Data = []byte(strings.Replace(schema, "reads", "observes", 1))
	if d := expect(t, f, "UNKNOWN_RELATION"); d.Line != 4 {
		t.Fatalf("expected type at line 4: %v", d)
	}
	a := f["docs/specs/x/a.md"]
	a.Data = []byte(strings.Replace(string(a.Data), "reads", "observes", 1))
	if _, err := load(f); err != nil {
		t.Fatal(err)
	}
}

func TestAllRelationErrors(t *testing.T) {
	f := fixture()
	f["docs/specs/x/a.md"] = spec("id: A\nrelationships:\n  - {type: other, target: missing}\n  - {type: reads, target: missing}\n  - {type: reads, target: A}", "actor")
	d := expect(t, f, "UNKNOWN_RELATION")
	if len(d.Additional) != 2 || d.Additional[0].Code != "UNKNOWN_REFERENCE" || d.Additional[1].Code != "WRONG_ENDPOINT_KIND" || d.Additional[1].Edge.Target != "A" {
		t.Fatalf("%+v", d)
	}
}

func TestCustomNestedField(t *testing.T) {
	f := fixture()
	f[schemaPath].Data = []byte(strings.Replace(schema, "- name: edge", "  - {name: detail, type: info, optional: true}\n- name: info\n  fields: [{name: valid, type: boolean}, {name: next, type: info, optional: true}]\n- name: edge", 1))
	f["docs/specs/y/b.md"] = spec("id: B\ndetail: {valid: true, next: {valid: false}}", "item")
	if _, err := load(f); err != nil {
		t.Fatal(err)
	}
	f["docs/specs/y/b.md"] = spec("id: B\ndetail: {valid: true, next: {valid: 'false'}}", "item")
	expect(t, f, "INVALID_TYPE")
}

func TestDuplicateRelation(t *testing.T) {
	f := fixture()
	f["docs/specs/x/a.md"] = spec("id: A\nrelationships:\n  - {type: reads, target: B}\n  - {type: reads, target: B}", "actor")
	g, err := load(f)
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Edges) != 1 || len(g.warnings) != 1 || g.warnings[0].Code != "DUPLICATE_RELATION" {
		t.Fatal(g)
	}
}
