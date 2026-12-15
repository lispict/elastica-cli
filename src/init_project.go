package main

import (
	"crypto/rand"
	"encoding/base32"
	"errors"

	"path"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

const initPrompt = "PROJECT.md を入口に、既存文書・実装・テストを調べ、採用済みの仕様と未決事項を分けて導入計画を示し、合意した範囲だけを docs/ に整理して、検証結果と未確認事項を残してください。"

const developmentGuide = "elastica/solum/development/README.md"

// Only these files are part of the development profile. Never copy the source
// project's own PROJECT.md, policy, model or working documents.
var initSourcePaths = []string{
	"elastica/germen.md",
	"elastica/radix/handoff.md",
	"elastica/radix/identity.md",
	"elastica/radix/impact.md",
	"elastica/radix/issue.md",
	"elastica/radix/reference.md",
	"elastica/radix/review.md",
	developmentGuide,
	"elastica/solum/development/customizations/handoff.md",
	"elastica/solum/development/customizations/impact.md",
	"elastica/solum/development/radix/specification.md",
	"elastica/solum/development/trials.md",
}

type initOrigin struct {
	Repository, Revision string
	Rules                []initRule
}

type initRule struct {
	Target  string
	Path    string
	Section string `yaml:"section,omitempty"`
	Changes []string
}

var invalidProfile = errors.New("invalid development profile")

func initRules(files map[string][]byte) ([]initRule, error) {
	var rules []initRule
	var radices, uses []string
	var solum string
	for _, name := range initSourcePaths {
		b := files[name]
		if len(b) == 0 {
			return nil, invalidProfile
		}
		if name != developmentGuide && !strings.Contains(name, "/radix/") {
			continue
		}
		bounds := delimiter.FindAllIndex(b, 2)
		if len(bounds) != 2 || bounds[0][0] != 0 {
			return nil, invalidProfile
		}
		node, err := decodeYAML(name, b[:bounds[1][0]])
		if err != nil || node.Kind != yaml.MappingNode {
			return nil, invalidProfile
		}
		f := fields(node)
		r := initRule{Path: name}
		if name == developmentGuide {
			solum, err = text(name, "id", f["id"])
			if err != nil || f["uses"] == nil || f["uses"].Kind != yaml.SequenceNode {
				return nil, invalidProfile
			}
			for _, item := range f["uses"].Content {
				id, err := text(name, "uses", item)
				if err != nil {
					return nil, invalidProfile
				}
				uses = append(uses, id)
			}
			r.Target = solum
		} else {
			refs := f["references"]
			if refs == nil || refs.Kind != yaml.SequenceNode || len(refs.Content) != 1 || refs.Content[0].Kind != yaml.MappingNode {
				return nil, invalidProfile
			}
			ref := fields(refs.Content[0])
			r.Target, err = text(name, "id", ref["id"])
			if err != nil || ref["specs"] != nil {
				return nil, invalidProfile
			}
			r.Section = strings.TrimSuffix(path.Base(name), ".md")
			section, err := text(name, "section", ref["section"])
			headings := headingPattern.FindAllSubmatch(b[bounds[1][1]:], -1)
			if err != nil || section != r.Section || len(headings) != 1 || string(headings[0][1]) != section {
				return nil, invalidProfile
			}
			radices = append(radices, r.Target)
		}
		rules = append(rules, r)
	}
	if contains(radices, solum) || !sameSections(radices, uses) {
		return nil, invalidProfile
	}
	return rules, nil
}

func buildInitProject(revision string, files map[string][]byte) ([]byte, error) {
	if !revisionPattern.MatchString(revision) {
		return nil, invalidProfile
	}
	rules, err := initRules(files)
	if err != nil {
		return nil, err
	}
	var entropy [7]byte
	rand.Read(entropy[:])
	suffix := base32.NewEncoding("0123456789ABCDEFGHJKMNPQRSTVWXYZ").EncodeToString(entropy[:])[:10]
	project := struct {
		ID, Kind, Name, Language string
		Paths                    map[string]string
		Inheritance              []initOrigin
	}{}
	project.ID = time.Now().UTC().Format("20060102-150405-") + suffix
	project.Kind, project.Name, project.Language = "project", "開発プロジェクト", "ja"
	project.Paths = map[string]string{"docs": "docs", "elastica": "elastica"}
	project.Inheritance = []initOrigin{{"local-git:" + revision, revision, rules}}
	var out strings.Builder
	out.WriteString("---\n")
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(project); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	out.WriteString(`---

# 開発文書の入口

[germen](elastica/germen.md) を土台に、[開発用 solum](elastica/solum/development/README.md) を使います。上記のローカル Git 原本のコミットから、共通の規約六つと開発用の規約、補足二つ、初見試験を含む計12ファイルを変更せずに取り込みました。原本の場所は記録していません。

## 文書を導入するとき

初期化では検査用モデルや仕様書を設置していません。既存文書、実装、テストを調べ、保守で答えたい問いと、記述の不足や食い違いを整理してから移行計画を示します。採用済みの仕様と未決事項を分け、合意した範囲だけを移し、検証結果と未確認事項を残します。

実装を変更する前に、対象の仕様と確認条件を確かめます。振る舞いを変えるときは、先に仕様と確認条件の変更範囲を定め、採用された範囲と実装を依頼された範囲を区別します。
`)
	return []byte(out.String()), nil
}
