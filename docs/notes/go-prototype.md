# Go での仕様 ID 読取実験

2026-12-13。[設計メモ](cli.md)の第一段階。入力は elastica `c5a407b28496825f131f2eb237503c44a3ca28cf`、ツールは elastica-cli `8b958d4206cd7bb6b528c8fa448abfb2ca33def1`。macOS arm64、Go 1.27.4、Ruby 2.6.10。手順は [README](../../README.md) を参照。

## 結果

- `compare.rb` で仕様64件の ID と定義パス、関係140件の始点・型・終点が全件一致した。行番号は Go のテストで別途確認した。
- 一時コピーで、未知の形式版、ID の二重定義、関係の YAML キー重複、参照切れ、数値の参照先を試した。既存の `project.rb` と Go は両方とも拒否した。Go は例えば E-007 の参照切れに対してファイルと8行目、関係型と対象を示した。
- 引用符のない `yes` を Ruby が真偽値、Go が文字列と解釈した。Go 試作では平文の `yes/no/on/off` とその先頭大文字・全大文字も文字列の欄で拒否し、引用を促す。引用した `"yes"` は両方とも文字列として解決を試みる。これは暫定対応。数値や日付などの全表記の互換性は未確認。Go 試作は YAML のアンカーとエイリアスを受け付けない。
- `go test ./...`、`go vet ./...`、`go mod verify` と既存 Ruby の16テスト186項目が成功した。

## 起動を含む所要時間

仕様の読込と ID 参照に対象を絞った。比較用の Ruby は既存の `load_yaml` を使い、定義パスと関係を収集する。正常な自己仕様での比較で、エラー検出範囲は完全には同じでない。

| コマンド | 最小 | 中央値 | 最大 |
| --- | ---: | ---: | ---: |
| Go の `check-refs` | 5.98 ms | 6.30 ms | 6.53 ms |
| Ruby の `compare.rb`（バイナリ指定なし） | 53.77 ms | 54.42 ms | 55.12 ms |

Python 3.14.3 の `perf_counter` で子プロセス起動から出力受取までを計測。順番を交互に入れ替え、各2回の予備実行後に各10回。標準出力はいずれも55バイト。ビルド時間は除外し、OS のキャッシュは消去していない。既存の Ruby 全件検査、1万件の履歴検索、長時間起動時の性能にはこの比率を適用できない。

## 配布と次の判断

`CGO_ENABLED=0` の macOS arm64 実行ファイルは 4,556,194 バイト。環境変数を空にして PATH を存在しない場所に設定しても自己仕様を読めた。`otool -L` で確認した依存先は OS の libSystem と libresolv。別端末や他の OS での実行、署名や配布の検証は未実施。

小さな検査を繰り返し呼ぶ用途では Go を引き続き第一候補とする。次の比較は、入力側のメタモデルから関係型と端点の制約を読み、未知の型・不正な接続を Ruby と同様に区別できるか。まだ Ruby の全件検査は置き換えない。

## メタモデル検証の追加

[Go の採用](cli.md#実装言語に-go-を採用する)後、入力 elastica `c5a407b28496825f131f2eb237503c44a3ca28cf` とツール elastica-cli `253f48b58c832d8dc4a089d0805007922ee5af7d` で確認した。前節の測定は初期の参照解決だけの版に対応する。

Go 側は入口のセクションとレコード名、基本型、フラグ、ID 解決などの処理を持つ。項目の型や必須・複数の指定、種別・主所属・判断状態の語彙、許可する関係の組は入力から読む。型の参照先を確認してから、定義自体を検査し、実際の入力の子だけを再帰的に辿る。定義の意図や業務上の妥当性は検証しない。

| 入力 | 確認結果 |
| --- | --- |
| 現行版 | 64件の定義位置と140件の関係が Ruby と一致 |
| 一時コピーで `reads` の始点を `function` に限定 | 両実装が E-037 → E-061、E-041 → E-040、E-030 → E-061 の3件を `WRONG_ENDPOINT_KIND` と判定 |
| E-007 に未知の関係型、未定義の参照先、許可されない終点を混在 | 診断コードと対象が3件とも一致 |
| 未知の端点種別、文字列の `many`、未定義の項目を宣言した3種類のモデル | それぞれを両実装が拒否 |

合成入力では独自語彙、再帰的な型、項目の追加、重複関係も確認。Go のテスト、静的検査、依存の検証と Ruby の16テスト186項目が成功した。

同じ macOS arm64 環境で、上記と同じ交互起動・各2回の予備実行後に10回ずつ計測した。Go の中央値は6.77 ms、Ruby の中央値は56.46 ms。今回は比較用 Ruby も `Model.inspect_graph` を呼び出し、両方とも標準出力は50バイト。コマンドと検査範囲は [README](../../README.md#cli-のビルドと動作を確認する) に記載した。プロジェクト全件検査の比較は未実施。

## プロジェクト全体の検査の追加

[テスト結果と追加修正](go-test-report.md#追加確認と修正)に移植時と修正後の版を記録した。

Go の `check-refs` に `--project`、`--issues`、`--history`、`--review` を加え、Ruby の `experiments/project.rb` と `project_test.rb`（16テスト186項目）が扱う検査を移した。使い方は [README](../../README.md#プロジェクト全体を検査する)。判断の結果の語彙（accepted・deferred・rejected）は Ruby と同じくコードに固定した暫定の扱いで、入力のメタモデルに置くかは開発者の判断待ち。

### 検査の対応

| 検査 | Ruby の失敗 | Go の診断コード | Go のテスト |
| --- | --- | --- | --- |
| `paths`・`paths.elastica` の解決、記録の検査 | `paths.docs`、`outside project`、ENOENT | `INVALID_PATH`、`INVALID_TYPE`、`OUTSIDE_PROJECT`、`READ_ERROR`、`NOT_DIRECTORY`、`UNKNOWN_FIELD` | `TestInvalidPathsAndNoFallback`、`TestOutsideSymlinks`、`TestPathsAndRename` |
| `development` の文字列と `branches.role` | `main.role` | `INVALID_TYPE`、`MISSING_FIELD` | `TestProjectHeader` |
| `inheritance` | `invalid revision`、`empty rules`、`unknown rule`、`duplicate source` | `INVALID_REVISION`、`EMPTY_RULES`、`UNKNOWN_RULE`、`DUPLICATE_SOURCE`、`INVALID_PATH` | `TestInheritance` |
| domains.yaml の値を ID として登録 | `duplicate ID` | `DUPLICATE_ID` | `TestDomainIDs` |
| 廃止台帳の形式 | `invalid retired-ids.txt` | `INVALID_RETIRED_LEDGER` | `TestLedgerFormat` |
| 台帳にある ID の再利用・参照 | `RETIRED_ID_REUSE`、`RETIRED_REFERENCE` | 同名 | `TestRetiredIDReuseAndReferences` |
| Issue の直下の読込、保管側の年・入れ子・リンク | `invalid archive year`、`expected regular file`、`outside project`、ENOENT | `INVALID_ARCHIVE_YEAR`、`NOT_REGULAR_FILE`、`OUTSIDE_PROJECT`、`READ_ERROR` | `TestArchiveValidation`、`TestOutsideSymlinks`、`TestArchivedIssues` |
| 全 ID の重複、保管側は closed のみ | `duplicate ID`、`archived Issue … expected closed` | `DUPLICATE_ID`、`ISSUE_NOT_CLOSED` | `TestIssue`、`TestArchiveValidation` |
| targets の解決（廃止済みは許容） | `unknown spec` | `UNKNOWN_REFERENCE` | `TestIssue`、`TestRetiredIDs` |
| 判断記録 | `duplicate decision`、`empty targets`、`outside issue targets`、`invalid outcome`、`invalid revision` | `DUPLICATE_DECISION`、`EMPTY_TARGETS`、`OUTSIDE_ISSUE_TARGETS`、`INVALID_OUTCOME`、`INVALID_REVISION` | `TestIssue`、`TestDecision` |
| 廃止記録 | `missing ledger entry`、`missing issue target`、`duplicate retirement`、`invalid retired_at`、`invalid replacement`、`missing retirement` | `MISSING_LEDGER_ENTRY`、`MISSING_ISSUE_TARGET`、`DUPLICATE_RETIREMENT`、`INVALID_RETIRED_AT`、`INVALID_REPLACEMENT`、`MISSING_RETIREMENT` | `TestRetiredIDs` |
| radix の references・section・specs | `section mismatch`、`empty specs`、`expected references list` | `SECTION_MISMATCH`、`EMPTY_SPECS`、`EMPTY_REFERENCES`、`MISSING_FIELD`、`NO_INPUTS` | `TestRadixReferences` |
| habitat の uses とリンク | `duplicate uses`、`unknown radix`、`radix links differ` | `DUPLICATE_USES`、`UNKNOWN_RADIX`、`RADIX_LINK_MISMATCH` | `TestHabitat`、`TestSharedAndRenamedRadix` |
| `--issues`・`--history`・`--review` | `revision mismatch`、`not accepted` など | `REVISION_MISMATCH`、`NOT_ACCEPTED`、`MISSING_DECISION`、`UNKNOWN_ISSUE`、`RETIRED_TARGET` | `TestHistoryAndReview`、`TestOutputIsRubyCompatible` |

Ruby の16テストはそれぞれ `compare_project.rb` の同番号の群に対応し、同じ入力を Ruby の `ProjectCheck` と Go の実行ファイルに与える。

### Ruby との照合結果

入力 elastica `c5a407b28496825f131f2eb237503c44a3ca28cf`、ツール elastica-cli `277fe3cfb9b94b20f2b14c234b43e52cbf2a9143` に未コミットの作業ツリーの変更を加えた版、macOS 26.7.3、Apple M4（arm64）、Go 1.27.4、Ruby 2.6.10。

- `compare_project.rb` は283項目で一致した。成功する入力（実 elastica を含む）は件数、`--issues`、全 ID の `--history`、全判断の `--review` の標準出力を1バイトまで照合する。失敗する入力は Ruby のメッセージと Go の診断コード・対象ファイルを上の対応で照合する。
- 実 elastica は64仕様・140関係・11 Issue・10判断・radix 7・habitat 3。`--issues`、76件の `--history`、全 `--review` が Ruby とバイト一致した。
- Go は `go test ./...`（31テスト・34サブテスト）、`go vet ./...`、`go mod verify` が成功した。既存の Ruby の16テスト186項目も成功した。
- 元の `compare.rb`（仕様モデル検査）も成功した。

### Ruby と意図的に異なる点

- 診断は Go がコード・ファイル・行を持つ。Ruby は最初の例外メッセージだけで、行を持たない。関係違反の複数件は両方が全件を返す。
- `format_version` の不正値と未対応値を Go は `UNSUPPORTED_VERSION` に統合している（Ruby は `invalid` と `unsupported` に分ける）。以前の Go 試作と同じ。
- Go は `os.Root` でプロジェクトの外へ出る読取を拒否する。絶対パスのシンボリックリンクはプロジェクト内を指していても `OUTSIDE_PROJECT` になる。Ruby の `realpath` は許可する。リンク経由の `docs` では、`--issues` などの `path` に Go は文書上のパス、Ruby は実体のパスを出す。
- 仕様の置き場の階層にあるシンボリックリンクを Go は拒否する（既存の挙動）。
- 検査の順序は完全には同じでない。Go は仕様を1ファイルずつ検査して登録するため、複数の誤りがある入力で最初の1件が Ruby と違い得る。走査順も Ruby は相対パス全体の整列、Go は階層ごと。単一の誤りと成功時の出力は一致する。
- 入力のメタモデルが `issue`・`habitat` などの記録を宣言していないか、Go が読む項目の型・複数指定を変えていると `INVALID_MODEL` で止める（Ruby は実行時の KeyError）。
- 保管側の `.md` 以外のファイルは両方とも読まないが、直下に非通常ファイルがあると両方が止まる。`.gitkeep` は Ruby の `extname` と同じく置き場の目印として扱う。
- `paths` の値の `docs:v1` は Go でも許可し、ドライブ名と解釈される `a:b` は両実装で拒否する（以前の Go 試作は `:` を一律に拒否していた）。

### 履歴検索の件数別の結果

`bench_history.rb` が elastica を一時領域に複製し、保管側へ生成した Issue（仕様3件を対象、判断1件）を加える。検索した ID は仕様 1 件（件数に比例して該当が増える）、Issue ID 1 件、存在しない ID。3種類すべてで Ruby と Go の出力がバイト一致した。

| 追加した保管済み Issue | 全件数 | 該当 | 別プロセス Go | 別プロセス Ruby | 読込 Go（同一プロセス） | 読込 Ruby | 読込後の検索 Go | 読込後の検索 Ruby |
| ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 100 | 111 | 6 | 12.65 ms | 93.06 ms | 10.06 ms | 41.18 ms | 0.01 ms | 0.03 ms |
| 1000 | 1011 | 48 | 61.02 ms | 316.20 ms | 57.58 ms | 250.40 ms | 0.06 ms | 0.21 ms |
| 10000 | 10011 | 471 | 561.96 ms | 2554.78 ms | 578.06 ms | 2409.02 ms | 0.68 ms | 2.38 ms |

別プロセスは子プロセス起動から出力受取までの中央値（Go は10回、10000件のみ5回。Ruby は5回、10000件のみ3回）で、予備実行なし、OS のキャッシュは消去していない。読込は全件検査 1 回の所要（Go は20回の平均、Ruby は 1 回）。読込後の検索は選択と JSON 化の中央値（Ruby は20回）、Go は `go test -bench` の 20 回の平均で、読込済みの状態に対する検索に限る。検査をやり直す現在の CLI では検索が読込に比べて小さいため、時間はほぼ読込で決まる。検索結果の索引を再利用する案は未決のまま。

`os.Root` の読込は、最初の実装ではファイルごとに複数回の `openat` を呼び、10000件で1.2秒かかった。ディレクトリ項目の種別を使い、1ファイルの開閉を1回にして半分以下になった。この結果は件数が増えるときも線形で、1万件を超える入力、Windows、Linux は未計測。

### 未解決の点

- 判断の結果の語彙をコード固定から入力のメタモデルへ移すか、開発者の判断が必要。
- Git オブジェクトの実在、採否の妥当性、台帳そのものの消去は検査しない（Ruby と同じ）。
- 履歴検索の件数だけを返す操作、検証済み索引の再利用、書き込みを伴う保管は未実装。
- 別の OS・CPU での実行と計測、10000件を超える入力、YAML の全表記の互換性は未確認。
