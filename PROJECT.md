---
id: 20261215-063631-CN3WA4G8YC
kind: project
name: elastica-cli
language: ja
paths: {docs: docs, elastica: elastica}
development:
  version_control: git
  commit_policy: reviewable_units
inheritance:
  - repository: https://github.com/lispict/elastica
    revision: 4a57105cce40150d07b9b79be6da036231ebb501
    rules:
      - target: 20261212-194006-62MK13VJYF
        path: elastica/radix/handoff.md
        section: handoff
        changes: []
      - target: 20261213-020037-88R3TC6JV8
        path: elastica/radix/identity.md
        section: identity
        changes: []
      - target: 20261212-194006-WJDKWHMWB3
        path: elastica/radix/impact.md
        section: impact
        changes: []
      - target: 20261212-194006-XB652GKPPW
        path: elastica/radix/issue.md
        section: issue
        changes: []
      - target: 20261213-020037-BPTC9GS17F
        path: elastica/radix/reference.md
        section: reference
        changes: []
      - target: 20261212-194006-Y531AFYNR1
        path: elastica/radix/review.md
        section: review
        changes: []
      - target: 20261212-194006-P01Q7QGX2W
        path: elastica/solum/development/README.md
        changes:
          - summary: 「仕様から始める（SDD）」節を維持する
            reason: 従来の採用版にあった仕様先行の手順を公開版への切り替えで失わないため
      - target: 20261212-194006-2KECWC0YZ0
        path: elastica/solum/development/radix/specification.md
        section: specification
        changes: []
---

# elastica-cli の保守

Go 版で、入力側の管理規約に照らして仕様や判断を読み、アーカイブ前の差分を確認できるようにします。[使い方](README.md)から始めます。

## 誰が何を決めるか

開発者が提案ごとに対象版、対象 ID、採用範囲、理由を決め、担当者が対応する課題に判断者とともに記録します。比較で決めた場合は比較元の版も残します。記録がない場合と明示して保留した場合を分けます。仕様の採用だけでは実装に進みません。

作成者は [開発用 solum](elastica/solum/development/README.md) に沿って変更を独立に確認できる単位でコミットし、確認者は元の版と提案、試験、除外範囲を照合します。作業ブランチを使い、統合と公開は別に判断します。

## 実装を始める前に

実装だけを頼まれた場合も、[開発用 solum の仕様先行手順](elastica/solum/development/README.md#仕様から始めるsdd)に沿って、まず対象の仕様と確認条件を確かめます。振る舞いを変える場合は、仕様として採用した範囲と実装を依頼された範囲を分けて記録します。

## どの規約を使うか

上記の版から [germen](elastica/germen.md)、共通 radix 六つ、開発用 solum 一式（専用 radix、引き継ぎ・影響範囲の補足と初見試験を含む）の計12ファイルを使います。公開版と異なるのは開発用 solum の README の「仕様から始める（SDD）」節だけです。この節は従来の採用版にあった内容を残しました。他用途の solum や共有元の作業方針は適用しません。

[検査用の定義](docs/metamodel/model.yaml) も同じ共有元・版の同じパスから無変更で採用し、[主所属](docs/metamodel/domains.yaml) だけをこの CLI 用に定めました。適用する定義は対象コミットにあるものです。自分の文書を検査するための定義で、実行ファイルが他のプロジェクトに適用する既定値ではありません。

共有元を更新するときは、採用時の原本と候補版、手元の本文を比較し、補足と定義も確認します。開発者が認めた範囲だけ、本文、出典版、残る違いと理由を一緒に更新します。不明な箇所は前の版を保ちます。

## 保守の入口

| 確かめたいこと | 仕様と同じ場所にある確認条件を読む |
| --- | --- |
| 導入時に何を新設し、何を変更しないか | [開発用規約の初期化](docs/specs/cli/開発用規約の初期化.md) |
| 入力の不足、警告と終了値をどう見分けるか | [仕様と規約の検査](docs/specs/cli/仕様と規約の検査.md) |
| 完了済みの課題やある版の採用範囲をどう調べるか | [課題と判断の読み取り](docs/specs/cli/課題と判断の読み取り.md) |
| 過去の記録を書き換えずにアーカイブを試算できるか | [アーカイブ前の試算](docs/specs/cli/保管前の試算.md) |

仕様の採用状態は各節と対応する判断記録で確認し、現行動作の観察だけを採用済みの仕様とはみなしません。[議論中の課題](docs/issues/) と [導入時の照合・再実行](docs/verification/導入記録.md) も参照し、対象と同じ版の根拠を確かめます。
