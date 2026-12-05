# さくさく六法

**さくさく六法** は [e-Gov 法令 API](https://laws.e-gov.go.jp/api/2/swagger-ui) を使って日本の法令を探し、条文を返す MCP サーバーです。Claude などの LLM クライアントから、法令の検索、条文の取得、改正履歴の確認ができます。

設計の詳細は [docs/spec.md](docs/spec.md) にあります。

## ツール

| ツール | できること |
|---|---|
| `search_laws` | 題名・法令番号・種別で法令を探す |
| `search_law_text` | 法令の本文を全文検索し、一致した箇所の抜粋を返す |
| `get_law_toc` | 法令の目次（編・章・節・款・目）を返す。附則と別表などは、オプションで含める |
| `get_law_text` | 法令本文の全体か、要素を指定した一部を Markdown で返す。長い本文は分割し、続きを `cursor` で取得する |
| `get_article` | 法令名と条番号（「民法」と「709条」など）で条文を返す |
| `list_revisions` | 法令の改正履歴を返す |

ツールの出力は JSON オブジェクトで、出典（`attribution`）を必ず含みます。

## 使い方

### 公開サーバーを使う

さくさく六法の公開サーバーを `https://sakusaku.starry.blue/mcp` で動かしています。自分でサーバーを起動しなくても、MCP クライアントにこの URL を Streamable HTTP のサーバーとして追加すれば使えます。認証はありません。

Claude Code からは次のコマンドで追加します。Claude.ai ではこの URL をカスタムコネクタとして追加します。

```bash
claude mcp add --transport http sakusaku-roppou https://sakusaku.starry.blue/mcp
```

公開サーバーではツールの呼び出しをクライアント IP ごとに 1 分あたり 60 回までに制限しています。e-Gov 法令 API への負荷を抑えるため、e-Gov への要求もクライアント IP ごとに制限しています。

> [!IMPORTANT]
> 公開サーバーは無保証で提供します。
>
> - 予告なく停止、変更、廃止することがあります。
> - 応答の正確さ、完全さ、新しさを保証しません。法令の正式な内容は [e-Gov 法令検索](https://laws.e-gov.go.jp/)で確かめてください。
> - 公開サーバーを使ったことで生じた損害について、運営者は責任を負いません。
> - 過度な利用があったときは、予告なく接続を制限することがあります。
>
> 止まると困る使い方では、次の節の手順で自分のサーバーを動かしてください。

### サーバーを起動する

Docker Compose で、Valkey と一緒に起動します。サーバーのイメージはこのリポジトリの Dockerfile からビルドします。

```bash
docker compose --profile app up -d --build
```

MCP のエンドポイントは `http://localhost:8080/mcp` です。手元でポート 8080 や 9090 を使っているときは、`SAKUSAKU_PORT` と `SAKUSAKU_METRICS_PORT` でポートを変えられます。

```bash
SAKUSAKU_PORT=18080 SAKUSAKU_METRICS_PORT=19090 docker compose --profile app up -d --build
```

### 配布物から起動する

main の最新のコンテナイメージは `ghcr.io/slashnephy/sakusaku-roppou:edge` で公開しています。リリースした版は `ghcr.io/slashnephy/sakusaku-roppou:<版>` のコンテナイメージと、[GitHub Releases](https://github.com/SlashNephy/sakusaku-roppou/releases) のバイナリ（Linux、macOS、Windows の amd64 と arm64）で配布します。どちらも起動には Valkey と環境変数 `VALKEY_ADDR` が要ります。

```bash
docker run -p 8080:8080 -e VALKEY_ADDR=valkey.example.com:6379 ghcr.io/slashnephy/sakusaku-roppou:edge
```

### MCP クライアントから接続する

Claude Code からは次のコマンドで追加します。

```bash
claude mcp add --transport http sakusaku-roppou http://localhost:8080/mcp
```

ほかの MCP クライアントでも、Streamable HTTP のサーバーとして `http://localhost:8080/mcp` を指定します。認証はありません。

## 設定

設定は環境変数で与えます。

| 環境変数 | 既定値 | 内容 |
|---|---|---|
| `VALKEY_ADDR` | （必須） | Valkey の接続先 |
| `LISTEN_ADDR` | `:8080` | MCP と `/healthz`・`/readyz` の待ち受けアドレス |
| `METRICS_ADDR` | `:9090` | Prometheus のメトリクス（`/metrics`）の待ち受けアドレス |
| `EGOV_BASE_URL` | `https://laws.e-gov.go.jp/api/2` | e-Gov 法令 API のベース URL |
| `EGOV_RATE_LIMIT` | `5` | e-Gov への要求の上限（全インスタンスの合計、回/秒） |
| `EGOV_CLIENT_RATE_LIMIT` | `2` | e-Gov への要求のクライアント IP ごとの上限（回/秒） |
| `EGOV_CLIENT_RATE_LIMIT_PER_MINUTE` | `20` | e-Gov への要求のクライアント IP ごとの上限（回/分） |
| `EXPECTED_INSTANCES` | `2` | Valkey に接続できないときに、e-Gov への上限を割り振るインスタンス数 |
| `CLIENT_RATE_LIMIT` | `60` | クライアント IP ごとのツール呼び出しの上限（回/分） |
| `TRUSTED_PROXIES` | （空） | `X-Forwarded-For` を信頼するプロキシの CIDR（カンマ区切り）。ロードバランサーを置くときは必ず設定する |
| `MAX_OUTPUT_CHARS` | `60000` | 本文の 1 回の出力の上限（文字数） |
| `LOG_LEVEL` | `info` | ログの出力レベル |
| `TOOL_TIMEOUT` | `60s` | 1 回のツール呼び出し全体の期限 |
| `SHUTDOWN_DELAY` | `5s` | SIGTERM を受けてから停止を始めるまでの待ち時間。その間 `/readyz` は 503 を返す |

Valkey は e-Gov の応答のキャッシュと流量制限のカウンターを、インスタンスの間で共有するために使います。Valkey は必須ですが、障害で接続できないときも、キャッシュなしで動き続けます。Valkey にはメモリの上限を設定し、`maxmemory-policy` を `volatile-lru` にしてください（`compose.yaml` を参照）。

## 開発

ツールチェーンは [mise](https://mise.jdx.dev/) で入れます。

```bash
mise install
```

よく使うタスクは次のとおりです。

| コマンド | 内容 |
|---|---|
| `mise run dev:valkey` | 開発用の Valkey を起動する |
| `mise run run` | サーバーを起動する（`127.0.0.1:18080` で待ち受ける） |
| `mise run test` | テストを実行する |
| `mise run test:valkey` | Valkey を起動し、Valkey を使うテストも含めて実行する |
| `mise run lint` | golangci-lint を実行する |
| `mise run fmt` | コードを整形する |
| `mise run release:snapshot` | 公開せずに、リリースのアーカイブを `dist/` に作る |

テストのモックは `go.uber.org/mock` の mockgen で生成します。interface を変えたら、`mise x -- go generate ./...` で作り直します。

## 出典とライセンス

法令のデータは [e-Gov 法令検索](https://laws.e-gov.go.jp/)から取得しています。e-Gov 法令検索のコンテンツには「[公共データ利用規約（第1.0版）](https://laws.e-gov.go.jp/terms/)」が適用されます。さくさく六法は取得した本文を Markdown に整形して返すので、ツールの出力には出典と加工の旨を付けています。

さくさく六法は法令の条文を返すだけで、法令の解釈や助言は行いません。

このリポジトリのソースコードは [MIT License](LICENSE) で公開します。
