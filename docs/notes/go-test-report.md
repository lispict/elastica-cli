# Go 版プロジェクト検査のテスト結果

実施日: 2026-12-13。elastica-cli は `277fe3cfb9b94b20f2b14c234b43e52cbf2a9143` に未コミットの作業ツリーの変更を加えた版。入力の elastica は `c5a407b28496825f131f2eb237503c44a3ca28cf`（変更なし）。macOS 26.7.3、Apple M4（arm64）、Go 1.27.4、Ruby 2.6.10。

| 確認 | コマンド | 結果 |
| --- | --- | --- |
| Go のテスト | `go test ./...` | 成功（31テスト、34サブテスト、文のカバレッジ 89.1%） |
| 静的検査 | `go vet ./...` | 成功 |
| 依存の検証 | `go mod verify` | 成功 |
| Ruby の既存テスト | `ruby experiments/project_test.rb` | 16テスト186項目、失敗0 |
| 仕様モデルの比較 | `ruby compare.rb ../../../elastica <check-refs>` | 一致（64仕様・140関係） |
| プロジェクト検査の比較 | `ruby compare_project.rb ../../../elastica <check-refs>` | 283項目すべて一致 |
| 履歴検索の比較 | `ruby bench_history.rb ../../../elastica <check-refs>` | 100/1000/10000件、各3種類の ID で一致 |

`compare_project.rb` の内訳は、Ruby の16テストに対応する群（各1〜40項目）と、実 elastica の88項目（件数、`--issues`、76件の `--history`、10件の `--review`）。Ruby 2.6 では `LANG=en_US.UTF-8` が必要。

開発中に失敗したのは Go の2テスト（相対リンクの指定、README のみのディレクトリの期待値）と比較スクリプトの期待値1件で、いずれも修正して再実行し成功した。

所要時間の表、Ruby との意図的な差異、未解決の点は [go-prototype.md](go-prototype.md#プロジェクト全体の検査の追加) にある。

## 追加確認と修正

上記の Sonnet の検査対象を `3aa0ebbcbf83212d08f3b87469598837ac9a42f3` で保存し、修正前に Go と Ruby のテスト、静的検査、283項目の一致を再確認した。次の二点は追加の入力で判明した。

- `issue.status` を省略可能にしたメタモデルで、状態を持たない Issue の読取が異常終了した。読取処理が必要とする項目を省略可能にした定義は `INVALID_MODEL` として拒否する。診断の位置は `paths.docs` に合わせる。判断と廃止の一覧は引き続き省略できる。
- Issue に真偽値の項目を追加すると、YAML の `True` と `FALSE` がそのまま出力され JSON として読めなかった。通常一覧と履歴の両方で小文字の真偽値になることを確認した。

入力 elastica `c5a407b28496825f131f2eb237503c44a3ca28cf`、修正後の elastica-cli `d6d08b024e189aeea95debbc9c450b8a06069252`。Go テスト（文のカバレッジ89.3%）、vet、モジュール検証、Ruby の16テスト186項目が成功し、仕様モデルとプロジェクト比較283項目が一致した。

追加の保管済み Issue が100・1,000・10,000件の各条件で、仕様 ID、保管済み Issue ID、該当なしの3種類の履歴が一致した。10,000件追加時の仕様 ID 検索は471件該当。プロセス起動と全件検査を含む中央値は Go 549.49 ms（5回）、Ruby 2,501.31 ms（3回）。一時データでの測定であり、実データの移動は行っていない。
