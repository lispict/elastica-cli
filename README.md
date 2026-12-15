# elastica-cli

`ela` は、elastica を使うプロジェクトで、開発用の規約を設置し、文書に書かれた仕様の ID や関係を検査するコマンドラインツールです。課題の一覧、過去の判断、アーカイブ前の差分も確認できます。

## ソースから試す

ビルドには Go 1.25 以上が必要です。初回は依存モジュールを取得します。このリポジトリのルートで実行してください。

```sh
out=$(mktemp -d) &&
(cd src && CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$out/ela" .) &&
"$out/ela" --help &&
"$out/ela" check . --project
```

最後のコマンドは、このリポジトリ自身の文書を検査します。ここまで試すのに、別の elastica リポジトリは不要です。以下でも同じシェルで `"$out/ela"` を使うか、実行ファイルの絶対パスを指定してください。

## 開発用の規約を設置する

信頼できる elastica のローカル Git リポジトリと、`--no-lazy-fetch` に対応した Git を用意します。導入先のルートで、`/path/to/elastica` を原本の絶対パスに置き換えて実行してください。導入先自体は Git リポジトリでなくても構いません。

```sh
"$out/ela" init --from /path/to/elastica
```

原本の HEAD を使います。版を固定するには、`--revision` に小文字の完全なコミット ID を指定します。原本の未コミットの変更は取り込みません。作成するのは `elastica/` と `PROJECT.md` だけです。どちらかがすでにある場合は上書きせずに停止します。

初期化が成功すると、文書の導入を頼むための一文が表示されます。その一文を導入先で作業する AI に渡し、導入範囲に合意してから文書を整理してください。`ela` は AI を呼び出さず、既存の文書も移動しません。失敗時は表示された断片を使わないでください。

自分のプロジェクトを検査するには、`PROJECT.md` の `paths.docs` が指す文書ルートに `metamodel/model.yaml`、`metamodel/domains.yaml`、検査対象の仕様を用意してから、`"$out/ela" check . --project` を実行します。初期化だけではこれらは作成されません。[初期化の仕様と確認条件](docs/specs/cli/開発用規約の初期化.md)も参照できます。

## 操作の選び方

| やりたいこと | 実行例 |
| --- | --- |
| 開発用の規約と PROJECT.md を設置する | `ela init --from SOURCE [--revision FULL_SHA]` |
| 仕様モデルを検査する | `ela check ROOT` |
| 仕様の定義位置と関係も出す | `ela check ROOT --details` |
| 課題と規約も含めて全件を検査する | `ela check ROOT --project` |
| 未完了の課題を一覧する | `ela issues ROOT` |
| 完了・アーカイブ済みを含む課題の履歴を読む | `ela history ROOT ID` |
| 採用済み判断の版を照合する | `ela review ROOT ISSUE KEY REVISION` |
| アーカイブした場合の差分を試算する（Git ルートで実行） | `ela archive ISSUE_ID --dry-run [--json]` |

`ela --help` で操作を確認できます。終了値は成功が 0、検査や処理の失敗が 1、引数エラーが 2 です。`archive` は試算専用で、ファイルを移動しません。

## プロジェクト全体を検査する

```sh
"$out/ela" check "$target" --project
"$out/ela" issues "$target"
"$out/ela" history "$target" "$id"
"$out/ela" review "$target" "$issue_id" "$decision_key" "$revision"
```

別のプロジェクトを検査する場合の例です。`target` はそのルート、`id` は履歴を読みたい仕様または Issue の ID です。`issue_id` と `decision_key`、`revision` には、その入力の判断記録にある Issue ID、判断キー、完全な版を指定します。再構成した履歴を入力するときは、元の履歴の版を流用しないでください。

`--project` は仕様モデルに加えて次の項目を検査します。対象は `PROJECT.md` の `paths`・`development`・`inheritance`、`retired-ids.txt`、`issues/*.md` と `archive/issues/<4桁の年>/*.md`（判断記録と廃止記録を含む）、radix と solum、全 ID の重複です。規約は `paths.elastica` の下を読み、現行形式では任意の `metamodel/radix-specs.yaml` で仕様との対応を確認します。現行の集計キーは `solums`、旧 `habitat` モデルの集計キーは従来どおり `habitats` です。`issues`、`history`、`review` は全件の検査後に読み取り、成功時に JSON を標準出力へ返します。`--details` は従来どおり仕様モデル検査にだけ使えます。失敗時は診断コード・ファイル・行を標準エラーに JSON で返し、終了値は 1 です。

関係が重複すると、`--project` も通常検査と同じ `warnings` を返します。件数には一度だけ含め、警告がないときは `warnings` を付けません。

診断コードは `DUPLICATE_ID`、`RETIRED_ID_REUSE`、`RETIRED_REFERENCE`、`UNKNOWN_REFERENCE`、`INVALID_RETIRED_LEDGER`、`INVALID_ARCHIVE_YEAR`、`NOT_REGULAR_FILE`、`ISSUE_NOT_CLOSED`、`DUPLICATE_DECISION`、`EMPTY_TARGETS`、`OUTSIDE_ISSUE_TARGETS`、`INVALID_OUTCOME`、`INVALID_REVISION`、`MISSING_LEDGER_ENTRY`、`MISSING_ISSUE_TARGET`、`DUPLICATE_RETIREMENT`、`INVALID_RETIRED_AT`、`INVALID_REPLACEMENT`、`MISSING_RETIREMENT`、`EMPTY_REFERENCES`、`EMPTY_SPECS`、`SECTION_MISMATCH`、`DUPLICATE_USES`、`UNKNOWN_RADIX`、`RADIX_LINK_MISMATCH`、`EMPTY_RULES`、`UNKNOWN_RULE`、`DUPLICATE_SOURCE`、`NO_INPUTS`、`NOT_DIRECTORY`、`OUTSIDE_PROJECT` などです。`review` の拒否は `UNKNOWN_ISSUE`、`MISSING_DECISION`、`NOT_ACCEPTED`、`REVISION_MISMATCH`、`RETIRED_TARGET` で返します。

判断の結果の語彙（`accepted`・`deferred`・`rejected`）は暫定でコードに固定しています。入力のメタモデルに置くかは未決です。

毎回、`paths.docs` から見た `issues/*.md` と `archive/issues/<4桁の年>/*.md` を読みます。アーカイブ先では `status: closed` のみ有効です。作業側には完了済みの記録も置けます。どちらの置き場も空または未作成なら0件として扱います。文書ルートの欠落、読取失敗、年の形式違反、二重配置などは検査エラーになります。各 Issue は対象ディレクトリの直下に置きます。

全件を検査した後、`issues` は closed を除いた一覧、`history` は指定した Issue または仕様 ID に関係する終了分を含む記録を JSON で返します。ファイルは移動しません。`review` は手元の判断記録から、指定キーで採用され、版が完全一致する範囲だけを返します。Git の実在確認、差分の抽出、実装の許可は含みません。

仕様の廃止は試験用の `retired-ids.txt` と Issue の `retirements` を照合します。現行の参照はエラー、廃止記録のある旧仕様への Issue の参照は履歴として扱います。対象は当該作業ツリーです。台帳そのものの消去や過去の版との不一致は検出しません。

## 完了した Issue のアーカイブを試算する

上のビルド後、対象の Git リポジトリのルートで実行します。`target` には対象 Git リポジトリのルートを、`closed_issue_id` には作業側に残る完了済み Issue の ID を指定します。アーカイブ済みの Issue を指定しても、移動候補は出ません。

```sh
(cd "$target" && "$out/ela" archive "$closed_issue_id" --dry-run)
(cd "$target" && "$out/ela" archive "$closed_issue_id" --dry-run --json)
```

未コミットの編集を含めて、移動とリンクの置換をメモリ内で試します。通常表示と JSON は同じ計画から生成します。終了値は成功が 0、検査による停止が 1、引数エラーが 2 です。移動先にファイルがなくても、Git がそのパスを無視する場合は `DESTINATION_IGNORED` で停止します。試算が停止した場合、計画に部分的な差分は含めません。CLI が書き込みエラーを受け取った場合は、標準出力の計画を使わず、標準エラーの `IO_ERROR` を確認してください。アーカイブ済みの文書から移動対象への相対リンクは、宛先を確認できる場合に限り、書き換えず警告で知らせます。ファイルを移動・編集するモードはありません。[対象範囲と制約](docs/notes/archive-dry-run.md#go-版の対象範囲)も確認してください。

## 保守する

[PROJECT.md](PROJECT.md) から仕様、確認条件、未決の課題を辿れます。設計の経緯と将来案は[設計メモ](docs/notes/cli.md)にあります。現行の実装は Go 版のみです。以前の実装との比較は[移植時の検証記録](docs/notes/go-test-report.md)に残しています。

## CLI のビルドと動作を確認する

このリポジトリのルートから実行します。別の elastica リポジトリは不要です。ビルドには Go 1.25 以上を使います。初回は依存モジュールの取得が必要です。

Go モジュールとテストは [src/](src/) にあります。以下のテストと静的検査が通り、ビルドした CLI でこのリポジトリの通常・詳細・全件検査と課題一覧の取得がすべて成功することを確認します。

```sh
(cd src && go test -count=1 ./... && go vet ./...) &&
out=$(mktemp -d) &&
(cd src && CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$out/ela" .) &&
"$out/ela" check . &&
"$out/ela" check . --details &&
"$out/ela" check . --project &&
"$out/ela" issues .
```

Unix で旧名も必要な場合に限り、上のビルド先で `check-refs` が未使用なら `ln -s ela "$out/check-refs"` で同じ実行ファイルを参照できます。初期化でリンクを作ることはありません。

全操作は `ela --help`（または `-h`）、アーカイブの試算だけなら `ela archive --help` で確認できます。ヘルプは対象を読まずに表示します。アーカイブの試算は対象 Git リポジトリのルートで実行し、`--dry-run` が必須です。

上の検査に成功したら、同じ場所から、履歴、判断の版照合、アーカイブ前の差分確認を一時的な Git リポジトリで試せます。合成試験には Git と Python 3.9 以上が必要です。

```sh
python3 docs/verification/check_cli.py "$out/ela"
```

合成試験では、記録と一致する版で採用範囲を取得し、異なる版では `REVISION_MISMATCH` を確認します。アーカイブの試算では未完了、移動候補あり、アーカイブ済みを区別し、入力に変更がないことを確かめます。[導入当時の実行記録](docs/verification/導入記録.md#再実行)も参照できます。

1. `PROJECT.md` の基本項目、形式の版（省略または整数の 1）、`paths.docs` を読みます。
2. 文書ルートの `metamodel/model.yaml` と `metamodel/domains.yaml` を読み、型参照、項目定義、種別、関係型と両端の制約、判断状態、主所属を検査します。どちらかが欠けても検査範囲を縮小して成功扱いにはしません。
3. `specs/*/*.md` で、第2レベル見出し直後の YAML から仕様 ID を集め、節内のリンクタイトル `関係型:対象ID` と YAML の `relationships` を検査します。リンクの宛先が別の ID の節を指す場合も失敗します。冒頭 YAML で1ファイル1仕様を定義した旧形式も読めます。関係の重複は `warnings` に残し、件数には一度だけ含めます。

成功時は標準出力に JSON で件数を返し、`--details` で定義位置と関係を追加します。検査範囲の表示は従来の `spec_references` から `spec_model` に変更しました。失敗時は標準エラーに JSON で診断を返します（行番号 0 は位置不明）。形式や構造の異常は最初の1件で停止します。関係の解決時は違反した関係を `edge`、2件目以降の診断を `additional` に含めます。終了値は成功 0、検査失敗 1、引数エラー 2 です。標準出力への書き込みがエラーを返した場合は、操作を問わず終了値 1 を返し、標準エラーに `IO_ERROR` の JSON 診断を出します。その場合、標準出力には結果の一部しかないことがあります。

## 読み込みと履歴検索の時間を測る

`src` に移動して実行します。プロジェクトのパスは絶対パスで指定します。以下はこのリポジトリと同じ親ディレクトリにある `elastica` の `E-040` を調べる例です。

```sh
ELASTICA_BENCH_ROOT="$(cd ../../elastica && pwd)" ELASTICA_BENCH_TARGET=E-040 \
  go test -run '^$' -bench 'Benchmark(Load|HistoryAfterLoad)$' -benchtime=20x -count=1
```

`BenchmarkLoad` は全件検査、`BenchmarkHistoryAfterLoad` は読込済みのデータからの検索と JSON 出力の生成を測ります。

## ライセンス

elastica-cli 独自のコード・テスト・付属文書（`docs/metamodel/domains.yaml` を含む）は、別の表示がない限り [MIT ライセンス](LICENSE)で利用できます。

`elastica/` 配下の規約と `docs/metamodel/model.yaml` は、lispict の elastica に由来する資料です。公開版との差分は開発用 solum の仕様先行手順だけです。これらには [CC BY 4.0](LICENSES/CC-BY-4.0.txt) が適用されます。[出典・採用版と第三者ライブラリの表示](THIRD_PARTY_NOTICES.md)を参照してください。

`ela init` で設置した規約を再配布するときは、指定した原本のライセンスを確認し、必要な出典や権利表示も添えてください。CLI を使って独自に作成した文書に、CLI のライセンスが自動で適用されることはありません。
