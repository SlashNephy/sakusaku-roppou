# AGENTS.md

さくさく六法は e-Gov 法令 API Version 2 を使って法令の情報を返す MCP サーバーです。Go で書き、Streamable HTTP で公開します。

## 設計書

設計は [docs/spec.md](docs/spec.md) にまとめています。

- 着手する前に、関わるセクションを読みます。
- 振る舞い、仕様、既定値を変える変更では、同じ PR で設計書の該当するセクションも修正します。設定の一覧（8 章）や、同じことを書いた別のセクションも忘れずに修正します。
- 設計書と実装が食い違っているのに気づいたら、どちらが正しいかを確かめて直します。
- e-Gov 法令 API の仕様は OpenAPI 定義だけでなく実際の応答でも確かめます。確かめた事項と確かめていない前提は、設計書 3 章などに分けて書きます。

## 範囲

- 法令の条文を返すだけで、法令の解釈や助言は行いません。
- 法令の本文を改変して返しません。整形は構造の表現に限り、文言は e-Gov の応答のまま保ちます（設計書 6 章）。
- 利用者が指定した法令と異なる法令を、黙って返しません。一意に定まらないときは候補を返します（設計書 5.7 節）。

## コードの構成

`internal` を domain、infrastructure、web の 3 層に分けています（設計書 10 章）。

- 依存は外側から内側へだけ向けます。domain はほかの層を、web は infrastructure を import しません。golangci-lint の depguard で検査しています。
- e-Gov の応答の形式は infrastructure で domain のモデルに変換します。domain に e-Gov の形式を持ち込みません。
- e-Gov への要求は `egov.Fetcher` を包むデコレーター（キャッシュ、再試行、流量制限、メトリクス）を必ず通します。デコレーターを通さずに e-Gov を呼びません。公開サーバーとして e-Gov への負荷を抑えるためです（設計書 7 章）。

## MCP ツールの出力

- 出力は JSON オブジェクトとし、フィールドは足すだけにします。名前の変更や削除はしません（設計書 5.2 節）。
- すべての出力に出典（`attribution`）を付けます。
- 本文の整形の結果が変わる変更では、`lawdoc.FormatVersion` を上げます。古い cursor がずれた位置の続きを返さないようにするためです。

## テスト

- テストは table testing で書き、アサーションは testify で書きます。
- モックは手書きせず、`go.uber.org/mock` の mockgen で interface から生成します。interface を変えたら `mise x -- go generate ./...` で作り直します。CI は生成し直した差分がないことを確かめます。
- 本文の整形のテストは e-Gov の実際の応答を `internal/domain/lawdoc/testdata/` に保存し、整形の結果を golden ファイルと比べます。整形を変えたら `UPDATE_GOLDEN=1 mise x -- go test ./internal/domain/lawdoc/` で golden ファイルを書き直し、差分を目で確かめます。

## タスク

ツールは mise で入れ、バージョンは `mise.toml` と `mise.lock` で固定しています。

| コマンド | 内容 |
|---|---|
| `mise install` | ツールを入れる |
| `mise run dev:valkey` | 開発用の Valkey を起動する |
| `mise run run` | サーバーを起動する |
| `mise run test` | テストを実行する |
| `mise run test:valkey` | Valkey を起動し、Valkey を使うテストも含めて実行する |
| `mise run lint` | golangci-lint を実行する |
| `mise run fmt` | コードを整形する |
| `mise run release:snapshot` | 公開せずに、リリースのアーカイブを `dist/` に作る |

lint の指摘は設定やコメント（`//nolint`）で抑えずに、コードを直して解消します。

## CI

- GitHub Actions の actions は、`uses:` にタグで書き、コミットは `gh actions-lock` で `.github/workflows/actions.lock` に固定します。actions を足したり上げたりしたら、`gh actions-lock` を実行します。
- ワークフローを変えたら、`mise x -- actionlint` で検査します。

## リリース

- 版は SemVer（`v1.2.3`）にします。main のコミットにタグ（`v*`）を打って push すると、`release.yml` がバイナリを GitHub Releases に、`image.yml` がコンテナイメージを ghcr.io に公開します。
- 配布の設定（`.goreleaser.yaml`）を変えたら、`mise run release:snapshot` で公開せずにアーカイブを作れるかを確かめます。

## 日本語の文章

- 設計書（`docs/spec.md`）は常体で書きます。README、AGENTS.md、コードのコメント、コミット、PR は、それぞれの既存の文体に合わせます。
- ログとエラーメッセージは英語で書きます。

## コミットと PR

- コミットメッセージと PR のタイトルは Conventional Commits の形式で、日本語で書きます。
- PR はできるだけ小さく保ちます。互いに依存する変更は `gh stack` で Stacked PR にします。
