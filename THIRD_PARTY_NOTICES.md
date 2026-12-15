# 出典と第三者ライセンス

## elastica から取り込んだ資料

- 著作者：lispict
- 共有元：[elastica の公開版](https://github.com/lispict/elastica/tree/4a57105cce40150d07b9b79be6da036231ebb501)（版と適用範囲は [PROJECT.md](PROJECT.md) にも記載）
- 対象：`elastica/` 配下の規約12ファイルと `docs/metamodel/model.yaml`
- 公開版との差分：`elastica/solum/development/README.md` の「仕様から始める（SDD）」節。公開版に含まれていないため、切り替え前の非公開採用版（`f5f4481d868d2529e5186b80340af90fd2db1687`）から引き続き収録しています。ほかの規約11ファイルと `docs/metamodel/model.yaml` は公開版と同一です。
- `docs/metamodel/domains.yaml` は elastica-cli 独自の定義
- ライセンス：[CC BY 4.0 の全文](LICENSES/CC-BY-4.0.txt)（[概要](https://creativecommons.org/licenses/by/4.0/)）

## CLI に含まれる外部コード

| 対象 | 出典と表示 |
| --- | --- |
| goldmark v1.7.8 | [MIT ライセンスと著作権表示](LICENSES/goldmark-LICENSE.txt) |
| go.yaml.in/yaml/v3 v3.0.4 | [ファイルごとのライセンス](LICENSES/go-yaml-LICENSE.txt)、[NOTICE](LICENSES/go-yaml-NOTICE.txt)、[Apache 2.0 全文](LICENSES/Apache-2.0.txt) |
| Go 1.25.0 のランタイムと標準ライブラリ | [Go のライセンス](LICENSES/go-LICENSE.txt)、[特許許諾](LICENSES/go-PATENTS.txt) |

実行ファイルを配布する前に、実際のビルドに含まれる依存モジュールと Go の版を確認し、該当する著作権表示とライセンス文を配布物に含めてください。Go の表示はここに記載の版のものです。別の版や追加の依存を使う場合は、実際に使用した配布元の表示に合わせてください。
