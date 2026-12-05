# さくさく六法 設計書

## 1. 概要

さくさく六法は [e-Gov 法令 API Version 2](https://laws.e-gov.go.jp/api/2/swagger-ui) を利用して法令の情報を返す MCP サーバーである。LLM クライアントが法令を探し、条文を読み、改正履歴をたどれるようにする。

- 実装言語は Go とする。
- トランスポートは Streamable HTTP とし、ステートレスに動作させる。
- ユーザー認証は持たない。
- 公開サーバーとしてコンテナで運用し、不特定多数の利用を想定する。サーバーはシングルバイナリ（とそのコンテナイメージ）で動かせるようにし、Kubernetes などのオーケストレーターでも動かせるようにする。キャッシュと流量制限のために Valkey を必須とする。

## 2. 目標

- LLM が少ない呼び出し回数で、目的の条文に到達できること。
- 条文を、条・項・号の構造が読み取れるテキストで返すこと。
- 公開サーバーとして、e-Gov への負荷を抑えること。キャッシュと流量制限によって実現する。
- クラウドネイティブな運用に親和的であること。
  - プロセスに状態を持たず、インスタンスを並べるだけで処理能力を増やせる。インスタンス間で共有する状態は Valkey に置く。
  - 設定は環境変数で与える。
  - 生存確認と準備確認のエンドポイント、Prometheus 形式のメトリクス、構造化ログを備える。
  - SIGTERM を受けたら、準備確認（`/readyz`）を失敗させてロードバランサーから外れるのを待ち、処理中の要求を終えてから止まる。

## 3. 前提とした e-Gov 法令 API の仕様

OpenAPI 定義（`https://laws.e-gov.go.jp/api/2/swagger-ui/lawapi-v2.yaml`、`info.version: 2.1.139`）と実際の応答で確かめた事項を記す。

- ベース URL は `https://laws.e-gov.go.jp/api/2` である。
- OpenAPI 定義に認証の定義はない。
- 応答はすべて GET で取得し、`response_format=json` で JSON を受け取る。
- 本文の JSON には 2 つの形式がある。
  - `json_format=full`: `{tag, attr, children}` の木構造。
  - `json_format=light`: タグ名をキーにした簡略形式。
- 本文取得の `elm` は `MainProvision-Article_709` のように要素を指定する。枝番号のある条は `MainProvision-Article_398_2` と書く。
- 該当する要素がないときは、エラー `{"code":"400021","message":"要素（elm）に合致する要素が法令本文に存在しません。"}` が返る。
- 法令の時点（`asof`）は 2017-04-01 以降しか指定できない。それより前を指定すると、`/laws`、`/keyword`、`/law_data` のいずれもエラー `400044`（「法令の時点（asof）には2017-04-01以降を指定してください。」）を返す。この制約は OpenAPI 定義には書かれておらず、実際の応答で確かめた。
  - 未来の日付は受け付けられ、その時点で施行されている予定の版（未施行の版）が返る。
  - 法令の改正履歴は 2017-04-01 時点で施行されていた版までさかのぼれる。民法では最も古い履歴が `129AC0000000089_20161013_428AC1000000027`（2016-10-13 施行）である。
- 民法全文の JSON は `json_format=light` で約 1.4 MB、6 章の整形に使う `json_format=full` で改正附則を含めると 1,618,343 バイトある。
- 本文の JSON 出力とキーワード検索の JSON 出力は、仕様上「試行版」とされている。形式が変わるおそれがあるため、整形処理は e-Gov の応答形式に依存する部分を 1 か所に閉じ込める。
- 応答ヘッダーは `cache-control: no-store` であり、レート制限を示すヘッダーはない。

### 3.1 利用規約

[e-Gov 法令検索の利用規約](https://laws.e-gov.go.jp/terms/)によれば、コンテンツには特記がない限り「公共データ利用規約（第1.0版）」（PDL1.0）が適用される。本サーバーに関係する定めは次のとおりである。

- コンテンツを利用する際は、出典を記載する。
- 編集・加工して利用する場合は、出典とは別に、編集・加工を行ったことを記載する。また、加工した情報を国が作成したかのような態様で公表してはならない。
  - 本サーバーは本文を Markdown に整形し、目次を抽出するので、加工に該当するものとして扱う（5.2 節）。

利用規約にはレート制限や利用申請の定めは見当たらなかった。公式の目安がないため、e-Gov へのリクエストは保守的な上限で運用する（7.2 節）。

## 4. 全体構成

```mermaid
flowchart LR
  Client[MCP クライアント] -->|Streamable HTTP| LB[ロードバランサー]
  LB --> App1[sakusaku-roppou]
  LB --> App2[sakusaku-roppou]
  App1 --> Valkey[(Valkey)]
  App2 --> Valkey
  App1 -->|HTTPS| EGov[e-Gov 法令 API v2]
  App2 -->|HTTPS| EGov
```

- 図はインスタンスを 2 つ並べた例である。インスタンスが 1 つでも同じ構成で動く。
- MCP の実装には公式 SDK `github.com/modelcontextprotocol/go-sdk` を使う。
- HTTP のルーティング、クライアント IP の決定、サーバーの起動と停止には `github.com/labstack/echo/v5` を使う。SDK の MCP ハンドラーは `echo.WrapHandler` で包んで `/mcp` に置く。
- `mcp.NewStreamableHTTPHandler` に `StreamableHTTPOptions{Stateless: true}` を渡し、ステートレスに動作させる。
  - サーバーからクライアントへの要求（sampling など）は使えなくなるが、本サーバーでは不要である。
  - SDK の文書によれば、プロトコル版 `2026-07-28` はステートレスモードでのみ受け付けられる。
- Valkey は次の 2 つの用途で全インスタンスから共有する。
  - 応答のキャッシュ（7.1 節）
  - 流量制限のカウンター（7.2 節）

## 5. MCP ツール

ツールは API とほぼ 1 対 1 に対応する基本ツールと、用途に合わせた少数の便利ツールで構成する。すべてのツールに `readOnlyHint: true` と `openWorldHint: true` の注釈を付ける。

| ツール | 種別 | 使う API | 用途 |
|---|---|---|---|
| `search_laws` | 基本 | `/laws` | 題名・法令番号・種別で法令を探す |
| `search_law_text` | 基本 | `/keyword` | 本文を全文検索する |
| `get_law_text` | 基本 | `/law_data` | 本文の全体か一部を返す |
| `list_revisions` | 基本 | `/law_revisions` | 改正履歴を返す |
| `get_law_toc` | 便利 | `/law_data` | 目次を返す（全文を取得し、サーバー側で抽出する） |
| `get_article` | 便利 | `/laws` → `/law_data` | 法令名と条番号で条文を返す |

各ツールの入出力は TypeScript の型の書き方で示す。`?` を付けたフィールドは、入力では省略でき、出力では値がなければ省く。

### 5.1 共通の入力

```typescript
// 法令の時点。YYYY-MM-DD 形式で、2017-04-01 以降に限る（3 章）。
// 省略すると、今日（日本時間）の日付を指定したものとして扱う。未来の日付を指定すると、未施行の版を対象にする。
type Asof = string;

// 法令の指定。次の 3 種類を受け付ける（e-Gov API のパス引数と同じ）。
//   law_id:          "129AC0000000089"
//   法令番号:         "明治二十九年法律第八十九号"
//   law_revision_id: "129AC0000000089_20260624_508AC0000000045"（版を固定するときに使う）
// get_article はこの 3 種類に加えて、法令の題名（"民法"）も受け付ける。
type LawRef = string;
```

- `asof` の形式と下限は、e-Gov を呼ぶ前にサーバーで検査し、違反していればツールエラーを返す。e-Gov への無駄な要求を省くためである。
- `law` に `law_revision_id` を指定したときは、`asof` を無視する（e-Gov API の仕様）。出力の `law.asof` にも示さない。
- `asof` を省いたときは今日の日付を明示して e-Gov に渡す。e-Gov の応答をキャッシュするとき（7.1 節）、キャッシュのキーに日付を含めるためである。日付を含めないと、改正法の施行日を過ぎても、最大で TTL の間、旧版を「現時点の法令」として返してしまう。

### 5.2 共通の出力

すべてのツールは出力を JSON オブジェクトとして返す。テキストだけを返すツールは作らない。将来フィールドを足せるようにするためである。

```typescript
// 法令の識別情報。
interface Law {
  law_id: string;          // "129AC0000000089"
  law_num: string;         // "明治二十九年法律第八十九号"
  title: string;           // "民法"
  law_type: string;        // "Act"（Constitution、Act、CabinetOrder など）
  law_revision_id: string; // 返した本文の版。get_law_text の law に渡すと、この版を取得できる
  asof?: string;           // 取得に使った時点。asof を指定しなかったとき、または law_revision_id で取得したときは省く
  revision_status: string; // 版の状態。"CurrentEnforced"（現在施行されている版）、"UnEnforced"（未施行の版）、"PreviousEnforced"（過去の版）など
  repeal_status: string;   // 廃止の状態。"None" は廃止されていない
}

// 出典と加工の旨。3.1 節の利用規約に沿って、すべての出力に付ける。
interface Attribution {
  source: string;       // "e-Gov 法令検索"
  url: string;          // "https://laws.e-gov.go.jp/law/{law_id}"。法令を特定しない検索では e-Gov 法令検索のトップページ
  retrieved_at: string; // e-Gov から取得した日時（RFC 3339）。キャッシュから返したときも、元の取得日時
  notice: string;       // "e-Gov 法令検索のデータをもとに、さくさく六法が整形"
}

// 本文を分割したときの位置。
interface Page {
  part: number;         // 1 から数えた番号
  total_parts: number;
  next_cursor?: string; // 続きを取得するための cursor。続きがなければ省く
}
```

- 出力の型は Go の構造体で定義し、`mcp.AddTool` に渡す。SDK がその型から `outputSchema` を作り、出力を `structuredContent` に載せる。
  - `get_law_toc` の目次の項目は自分自身を子に持つので、SDK は型から `outputSchema` を作れない（起動時に panic する）。この項目だけは `$defs` と `$ref` で再帰を表したスキーマを明示する。
- `content` には何も設定しない。出力を JSON にした文字列は SDK が `TextContent` に入れる。MCP の仕様が勧める形であり、`structuredContent` を読まないクライアントも同じ情報を受け取れる。
- フィールドは足すだけにし、名前の変更や削除はしない。変更が必要になったときは、新しいフィールドを足して古いフィールドを残す。
- 本文や抜粋のように LLM が読む文章は、Markdown の文字列として 1 つのフィールドに入れる。
- 未来の `asof` や過去の `law_revision_id` を指定すると、現行の版でない本文が返る。その場合も黙って返さず、`law.revision_status` と `law.repeal_status` で現行の版でないことを示す。
- 流量制限の超過、e-Gov の障害、入力の誤りのように処理そのものが失敗した場合は、`isError` を立てたツールエラーとして、理由を文章で返す。法令が一意に定まらない場合や条がない場合は失敗として扱わず、`status` などのフィールドで表す。

#### 本文の分割

- 本文のフィールド（`text`）の上限は初期値を 60,000 文字とし、設定（`MAX_OUTPUT_CHARS`）で変更できる。本文が上限を超える場合は、分割して返す。
  - 上限の対象は `text` だけである。ほかの出力は件数で大きさを抑える。`search_laws`、`search_law_text`、`list_revisions` の `limit` は最大 100 件とする。`get_law_toc` は件数を制限しないが、項目の数は法令の構成で決まり、附則を含めても数百件にとどまる。
  - 同じ JSON が `structuredContent` と `TextContent` の両方に載るので、応答の大きさは出力の約 2 倍になる。
- 分割は条・項・号・表の行の切れ目で行う。文の途中では切らない。1 つの文だけで上限を超える場合に限り、その文の途中で切る。
- 分割した応答では `page` に位置と `next_cursor` を入れる。あわせて `hint` フィールドに、続きは `cursor` を渡して取得すること、`get_law_toc` で範囲を絞れることを書く。
- `cursor` は次の値を符号化した文字列とする。サーバーは状態を持たないので、`cursor` だけで続きを特定できるようにする。
  - 利用者が指定した法令（`law`）と時点（`asof`）、最初の取得で e-Gov に渡した時点
  - 返した版の `law_revision_id`
  - `elm` と `include_amendment_suppl_provision`
  - 分割に使った文字数の上限と、整形の規則の版
  - 分割の位置
- 続きは最初の取得と同じ法令の指定と時点で取得する。キャッシュのキーが最初の取得と同じになり、キャッシュに当たる。取得した版が `cursor` の `law_revision_id` と違えば（取得の間に法令が改正された）、`law_revision_id` で版を固定して取得し直す。途中で法令が改正されても、同じ版の続きが返る。
- 文字数の上限か整形の規則が変わると分割の位置がずれるので、`cursor` を発行したときと上限か整形の規則の版が違えば、`cursor` を受け付けずにエラーを返す。インスタンスごとに上限が違う場合や、整形を変えたデプロイの途中で起きる。整形の規則の版は、整形の結果が変わる変更をしたときに上げる。

### 5.3 `search_laws`

法令を題名・法令番号・種別などの条件で探す。

```typescript
interface SearchLawsInput {
  title?: string;             // 題名（部分一致）
  law_num?: string;           // 法令番号（部分一致）
  law_type?: string[];        // 種別（Constitution、Act、CabinetOrder、ImperialOrder、MinisterialOrdinance、Rule、Misc）
  include_repealed?: boolean; // 廃止された法令も含めるか。既定は false
  asof?: Asof;
  limit?: number;             // 既定は 20、最大は 100
  offset?: number;
}
// title、law_num、law_type のうち、少なくとも 1 つを指定する。

interface SearchLawsOutput {
  laws: LawSummary[];
  total_count: number;
  next_offset?: number;       // 続きを取得するための offset。続きがなければ省く
  attribution: Attribution;
}

interface LawSummary extends Law {
  title_kana: string;         // "みんぽう"
  promulgation_date: string;  // 公布日 "1896-04-27"
}
```

- `include_repealed` が `false` のときは、e-Gov に `repeal_status=None` を渡して絞り込む。
- 一致する法令がないとき、e-Gov はエラーコード `404001` を返すことがある。この場合はエラーにせず、空の `laws` を返す。

### 5.4 `search_law_text`

法令の本文を全文検索する。

```typescript
interface SearchLawTextInput {
  keyword: string;            // 空白で区切ると AND 検索になる。ワイルドカードは *（0 文字以上）と ?（1 文字）
  law_type?: string[];
  asof?: Asof;
  limit?: number;             // 一致箇所の件数。既定は 20、最大は 100
  offset?: number;
}

interface SearchLawTextOutput {
  hits: LawTextHit[];
  total_count: number;        // e-Gov の total_count。単位（法令の数か一致箇所の数か）は OpenAPI 定義から読み取れず、確かめていない
  next_offset?: number;
  attribution: Attribution;
}

interface LawTextHit {
  law: Law;
  position: string;           // 一致した位置（e-Gov の position。"mainprovision"、"caption"、"toc" など）
  excerpt: string;            // 抜粋。一致した語を Markdown の太字（**語**）で示す
}
```

- e-Gov には `highlight_tag` で一致箇所を囲むタグを指定し、そのタグを Markdown の太字に置き換えて `excerpt` に入れる。
- 一致する箇所がないとき、e-Gov はエラーコード `404001` を返す。この場合はエラーにせず、空の `hits` を返す。
- OR 検索と NOT 検索の書き方は確かめられていない。`OR` や `|` を使うと、0 件かエラーになった。

### 5.5 `get_law_toc`

法令の目次を返す。大きな法令で、本文を取得する範囲を決めるために使う。

```typescript
interface GetLawTOCInput {
  law: LawRef;                          // 題名は受け付けない
  asof?: Asof;
  include_suppl_provisions?: boolean;   // 附則（改正附則を含む）も並べるか。既定は false
  include_appendices?: boolean;         // 別表・様式・付録なども並べるか。既定は false
}

interface GetLawTOCOutput {
  law: Law;
  toc: TOCNode[];
  attribution: Attribution;
}

interface TOCNode {
  kind: string;               // "part" | "chapter" | "section" | "subsection" | "division"
                              // | "article" | "suppl_provision" | "appdx_table" | "appdx_style" など
  title: string;              // "第五章　不法行為"
  elm: string;                // get_law_text にそのまま渡せる要素の指定。"MainProvision-Part_3-Chapter_5"
  article_range?: {           // 含まれる最初と最後の条。条を含まなければ省く
    first: string;            // "第七百九条"
    last: string;             // "第七百二十四条の二"
  };
  children?: TOCNode[];
}
```

出力の例（民法、一部）:

```json
{
  "law": { "law_id": "129AC0000000089", "title": "民法", "...": "..." },
  "toc": [
    {
      "kind": "part", "title": "第三編　債権", "elm": "MainProvision-Part_3",
      "article_range": { "first": "第三百九十九条", "last": "第七百二十四条の二" },
      "children": [
        { "kind": "chapter", "title": "第五章　不法行為", "elm": "MainProvision-Part_3-Chapter_5", "...": "..." }
      ]
    },
    { "kind": "suppl_provision", "title": "附　則（大正一五年四月二四日法律第六九号）", "elm": "SupplProvision[1]" }
  ],
  "attribution": { "...": "..." }
}
```

- 本則は編・章・節・款・目を入れ子にして並べる。章や節を持たない法令では、条ごとに条番号と見出し（`ArticleCaption`）を並べる。
- 附則と、別表・様式・付録などは、既定では並べない。民法では附則が 67 件あり、並べると目次の大半を占めて本則の構成が読みにくくなるためである。
  - `include_suppl_provisions` を `true` にすると、附則を改正附則を含めて 1 つずつ、題名（改正法令の番号を含む）と `elm` を並べる。
  - `include_appendices` を `true` にすると、`MainProvision` の外にある別表・様式・付録など（`AppdxTable`、`AppdxStyle`、`Appdx` など）の題名と `elm` を並べる。
  - 附則と別表などは、知りたい場面が違う（改正の経過を追うときと、表の数値を引くとき）ので、指定を分ける。
- `elm` は、要素に `Num` 属性があれば `Chapter_5` の形、なければ同じ要素の中での順番で `SupplProvision[1]` の形にする。
- 全文を e-Gov から取得したうえで、サーバー側で見出しを抽出する。全文の応答はキャッシュするが、抽出した目次はキャッシュしない。

### 5.6 `get_law_text`

法令本文の全体、または `elm` で指定した一部を返す。

```typescript
interface GetLawTextInput {
  law?: LawRef;                                // cursor を指定しないときは必須。題名は受け付けない
  elm?: string;                                // 取得する要素。省略すると全文
  asof?: Asof;
  include_amendment_suppl_provision?: boolean; // 全文を取得するとき、改正附則も含めるか。既定は false
  cursor?: string;                             // 続きを取得するための cursor。指定すると、ほかの入力は無視する
}

interface GetLawTextOutput {
  law: Law;
  elm?: string;
  text: string;                                // 第 6 章の規則で整形した本文（Markdown）
  page: Page;
  hint?: string;                               // 分割したときの、続きの取得方法の案内
  attribution: Attribution;
}
```

- `elm` は e-Gov の文法をそのまま受け付ける。`get_law_toc` が返す `elm` をそのまま渡せる。
- 全文を取得するときは、既定で改正附則を省く。`include_amendment_suppl_provision` を `true` にすると含める。
- `elm` を指定したときは改正附則を省かない。附則を `SupplProvision[2]` のように順番で指定するので、省くと順番がずれるためである。
- 該当する要素がないとき（e-Gov のエラー `400021`）は、`get_law_toc` で `elm` を確かめるよう促すツールエラーを返す。

### 5.7 `get_article`

法令名と条番号で条文を引く。

```typescript
interface GetArticleInput {
  law: LawRef | string;       // law_id、法令番号、law_revision_id、または法令の題名（"民法"）
  article: string;            // "709"、"709条"、"第七百九条"、"398条の2"、"398の2" など
  paragraph?: number;         // 項番号
  item?: number;              // 号番号。paragraph と一緒に指定する
  item_num?: string;          // 号番号を文字列で指定する。"8の2"、"八号の二" のような枝番号のある号に使う。item とは一緒に指定しない
  asof?: Asof;
}

interface GetArticleOutput {
  status: "found" | "ambiguous" | "not_found" | "law_not_found";
  law?: Law;                  // found と not_found のとき、解決した法令
  elm?: string;               // e-Gov に渡した要素の指定。"MainProvision-Article_709"
  article?: {                 // found で、条全体を取得したときだけ
    title: string;            // "第七百九条"
    caption: string;          // "（不法行為による損害賠償）"。見出しがなければ空
  };
  text?: string;              // found のとき、第 6 章の規則で整形した条文
  page?: Page;
  hint?: string;
  candidates?: Law[];         // ambiguous のとき、最大 10 件
  attribution: Attribution;
}
```

| `status` | 意味 |
|---|---|
| `found` | 条文を取得できた |
| `ambiguous` | 題名から法令を一意に定められなかった。`candidates` から `law_id` を選んで呼び直してもらう |
| `not_found` | 法令は定まったが、該当する条がない（e-Gov のエラー `400021`） |
| `law_not_found` | 題名で探しても、法令が 1 件もない |

処理の流れは次のとおりである。

1. `law` が `law_id`、法令番号、`law_revision_id` の形式であれば、そのまま使う。
2. そうでなければ題名として `/laws` を `law_title` で検索し、法令を一意に定める。
   - 現行の法令（`repeal_status=None`）のうち、題名が完全に一致するものが 1 件あれば、それを採る。
   - 完全に一致するものがなく、部分一致の結果がちょうど 1 件であれば、それを採る。
   - それ以外の場合は本文を取得せず、`ambiguous` を返す。
   - 利用者が指定した法令と異なる法令の条文を、黙って返してはならない。たとえば「民法」の指定を「民法施行法」に解決してはならない。一意に定まらないときは、必ず候補を返して選ばせる。
   - 検索は最大 100 件を取得する。部分一致が 100 件を超えて完全一致を見落としても、候補を返すだけで、別の法令は選ばない。
   - 過去の `asof` を指定したときも、現行の法令（`repeal_status=None`）で絞り込む。その時点では廃止されていなかった法令がこの絞り込みで除かれるかは、確かめていない。
3. `article` を、半角数字と枝番号の列（例: `398_2`）に正規化する。漢数字は算用数字に変換する。
4. `elm` を組み立てて `/law_data` を呼ぶ。
   - 組み立て例: `MainProvision-Article_398_2`。`paragraph` と `item` があれば、`-Paragraph_1-Item_2` のように続ける。`item_num` の "8の2" は `-Item_8_2` になる（所得税法 2 条 1 項 8 号の 2 で、e-Gov が受け付けることを確かめた）。
   - 対象は本則（`MainProvision`）だけとする。附則の条文は `get_law_toc` で `elm` を確かめたうえで `get_law_text` を使って取得する。
5. 条文が上限を超える場合は、5.2 節のとおり分割する。続きは `get_law_text` に `cursor` を渡して取得する。
6. 条がない（`not_found`）ときは、e-Gov の応答に法令の情報がないので、同じ時点の法令の情報を `/laws`（`law_revision_id` を指定したときは `/law_revisions`）で取り直して `law` に入れる。取り直せなかったときも、`law.law_id` には指定された法令を入れる。

### 5.8 `list_revisions`

法令の改正履歴を返す。

```typescript
interface ListRevisionsInput {
  law: LawRef;                // law_id または法令番号
  limit?: number;             // 既定は 20、最大は 100
}

interface ListRevisionsOutput {
  law: Law;                   // 現在施行されている版の情報
  revisions: Revision[];      // 新しい順
  total_count: number;
  attribution: Attribution;
}

interface Revision {
  law_revision_id: string;            // get_law_text の law に渡すと、この版の本文を取得できる
  amendment_enforcement_date: string; // 施行日
  amendment_law_title: string;        // 改正法令の題名
  amendment_law_num: string;          // 改正法令の法令番号
  is_current: boolean;                // 現在施行されている版か
  status: string;                     // e-Gov の current_revision_status（CurrentEnforced、UnEnforced、PreviousEnforced など）
}
```

- e-Gov API には件数指定がないので、全件を取得してキャッシュし、サーバー側で `limit` 件に絞る。
- 改正履歴は 2017-04-01 時点で施行されていた版までしかさかのぼれない（3 章）。

## 6. 本文の整形

e-Gov の本文 JSON（`json_format=full`）を Markdown に変換する。`full` を採るのは、`light` では属性の大半が落ちるためである。

整形は構造の表現に限り、文言は e-Gov の応答のまま保つ。法令の本文を改変して返すことは、技術的に動作していても失敗とみなす。

- 見出し（編・章・節・款・目）は Markdown の見出しにする。深さは 2 から始め、最大 6 で止める。
- 条は `ArticleTitle` と `ArticleCaption` を太字で 1 行に並べる（例: `**第七百九条**（不法行為による損害賠償）`）。
- 項は項番号（第 1 項は表示しない慣行に合わせて省略する）に続けて本文を書く。
  - 古い法令は原文に項番号がなく、e-Gov の `ParagraphNum` が空になる（日本国憲法、労働基準法など）。この場合は第 2 項以降に `Num` 属性から `〔２〕` の形で番号を補う。括弧で、原文にない番号であることを示す。
- 号・号の細分（イ、ロ、ハ、(1)…）は、字下げした箇条書きにする。
- ルビの読みは出力しない。括弧などで読みを添えると、法令の原文に多い括弧書きと見分けられなくなるためである。
- 原文の文字は Markdown の記号（`*`、`_`、`#` など）を含めてエスケープしない。法令の本文にこれらの記号が出てくることはまれで、エスケープの `\` を足すと原文にない文字が増えるためである。表のセルの中の `|` だけは、表が崩れるのでエスケープする。
- 表（`TableStruct`）は、Markdown の表に変換する。セルの結合など表しきれない構造は、各セルの文字列を順に並べて保つ。
- 図（`Fig`）など本文に含まれないものは、`［図］` のような占位文字列で示す。
- 文言の追加、省略、言い換えはしない。整形で失われる情報は構造の表現（字下げや改行）に限る。

e-Gov の応答形式に依存する処理は、このパッケージだけに置く。

## 7. 公開サーバーとしての保護

公開サーバーの利用が増えても、e-Gov へのリクエストがそれに比例して増えないようにする。キャッシュで同じ要求を省き、流量制限で全体の量に上限を設ける。

### 7.1 キャッシュ

e-Gov への問い合わせ結果を Valkey にキャッシュする。

| 対象 | TTL |
|---|---|
| `law_revision_id` を指定した `/law_data`（内容が変わらない） | 7 日 |
| それ以外の `/law_data` | 24 時間 |
| `/laws`、`/keyword`、`/law_revisions` | 1 時間 |
| e-Gov が 4xx を返した結果（408 と 429 を除く） | 10 分 |

- キーは `sakusaku:v1:` に、エンドポイントと、正規化した引数のハッシュを続けたものとする。
- 値は e-Gov の応答本文と取得日時、または 4xx のエラー（ステータス、エラーコード、メッセージ）を zstd で圧縮して保存する。取得日時はキャッシュから返すときも出典の `retrieved_at` に元の取得日時を示すために保存する。
- 408 と 429 は時間を置けば通りうるのでキャッシュしない。e-Gov がこれらを返すかは確かめていない（OpenAPI 定義に 429 はない）。
- `law_revision_id` を指定した本文の内容は変わらないものとして、7 日保存する。e-Gov が同じ版のデータを訂正することがあるかは確かめていない。
- `asof` を省いたときも今日の日付を e-Gov に渡すので（5.1 節）、キャッシュのキーには日付が入る。日付が変わればキーも変わり、施行日をまたいで旧版を返さない。
  - その代わり、日付が変わる 0 時（日本時間）に、`asof` を省いた要求のキャッシュが一斉に使われなくなり、そのあとしばらく e-Gov への要求が増える。増えた要求は流量制限（7.2 節）の範囲に収まり、超えた分は待つか混雑のエラーになる。
- インスタンス内では `singleflight` を使い、同じキーへの同時の問い合わせを 1 回にまとめる。
  - まとめた問い合わせは、呼び出し元の 1 つが取り消されたり期限を過ぎたりしても止めずに、ほかの呼び出し元への結果とキャッシュを作る。
  - 呼び出し元は、自分の期限（7.4 節のツール呼び出しの期限）が来たら、まとめた問い合わせの終わりを待たずに戻る。
- Valkey に接続できないときは、キャッシュを使わずに処理を続ける。この状態をログとメトリクスに出す。
- Valkey への 1 回の操作は 500 ミリ秒で打ち切る。打ち切らないと、Valkey が止まったときに呼び出しが返らなくなる（PoC で確認した）。
- 起動時に Valkey へ接続できないときも、起動を止めずに Valkey なしで動く。接続できるまで 10 秒ごとに接続を試み、接続できたらキャッシュと流量制限に Valkey を使い始める。

### 7.2 流量制限

クライアントからのツール呼び出しと e-Gov へのリクエストの 2 段で制限する。e-Gov へのリクエストは全体の上限に加えてクライアントごとにも数える。

- クライアントごとの制限
  - クライアント IP ごとに、ツール呼び出しの回数を制限する。初期値は 60 回/分。IPv6 は /64 のプレフィックスごとに数える。アドレスを変えて制限を逃れられないようにするためである。
  - IP は信頼するプロキシの CIDR（設定）から来た `X-Forwarded-For` を右からたどって決める。echo の `ExtractIPFromXFFHeader` を使う。echo は既定でループバック、リンクローカル、プライベートのアドレスも信頼するので、それらを外し、設定した CIDR だけを信頼する。
  - 4 章の構成図のようにロードバランサーを置くときは、`TRUSTED_PROXIES` にロードバランサーのアドレスを設定しなければならない。設定しないと、すべての利用者がロードバランサーの 1 つの IP として数えられ、まとめて制限される。
  - 上限を超えた場合は、ツールのエラーとして、再試行までの目安の秒数を返す。
  - Valkey に接続できないときは、インスタンスごとのメモリ上の制限に切り替える。メモリ上のカウンターは 100,000 個までとし、上限に達したら既存のカウンターを無作為に 1 つ捨ててから新しいクライアントを数える。新しいクライアントを拒否すると、多数の IP から要求されたときにほかの利用者まで締め出されるためである。古い窓のカウンターは、窓が変わったときにまとめて捨てる。
- e-Gov へのリクエスト全体の制限
  - 全インスタンスの合計で、e-Gov へのリクエスト数を制限する。初期値は 5 回/秒で、設定で変更できる。
  - Valkey 上で 1 秒ごとの固定窓で数える。窓の境目では短い間に上限の 2 倍まで送りうる。
  - 順番が来ないときは最大 5 秒待ち、それでも来なければ「混雑している」旨のエラーを返す。
  - Valkey に接続できないときは、インスタンスごとのメモリ上の制限に切り替え、その上限を「全体の上限 ÷ 想定インスタンス数」（設定）とする。割り算の端数は切り捨て、1 を下回らないようにする。既定値では 5 ÷ 2 = 2 回/秒になり、全インスタンスの合計が全体の上限を超えないよう保守的に割り振る。
- e-Gov へのリクエストのクライアントごとの制限
  - クライアント IP ごとに、e-Gov へのリクエスト数を 2 回/秒と 20 回/分に制限する。どちらも設定で変更できる。
    - 秒あたりの上限は短い間にまとめて呼んだときの集中を抑える。
    - 分あたりの上限は使い続けるクライアントを抑える。ツール呼び出しは 1 クライアント 60 回/分（平均 1 回/秒）まで許すので、秒あたりの上限だけではキャッシュに当たらない検索を続ける 5 つの IP で全体の枠（5 回/秒）を使い切れる。20 回/分（平均 0.33 回/秒）なら、使い切るには 15 以上の IP が要る。
    - 分あたりの上限に達したときは、次の分まで待つと 5 秒を超えるので、待たずにエラーを返す。
  - キャッシュはこの制限の外側にあるので、キャッシュに当たった要求は数えない。
  - クライアント IP は web のミドルウェアで決め、要求の `context` に入れて infrastructure へ渡す。
  - 順番が来ないときは、全体の制限と同じく最大 5 秒待ち、それでも来なければエラーを返す。

### 7.3 Valkey

- キャッシュと流量制限のカウンターは同じ Valkey に置く。どちらのキーも TTL を持つ。
- Valkey にはメモリの上限を設定し、上限に達したら TTL を持つキーのうち使われていないものから消す（`maxmemory-policy volatile-lru`）。開発用の `compose.yaml` では 256 MB にしている。
  - キャッシュが消えると、e-Gov への要求が増えるだけで、結果は変わらない。
  - 流量制限のカウンターが消えると、その窓の数え直しになり、一時的に上限を超えて許可しうる。
- 本番の Valkey の上限はキャッシュする本文の大きさ（民法の全文は圧縮前で約 1.6 MB）と利用の量を見て決める。

### 7.4 e-Gov への接続

- タイムアウトは 30 秒とする。
- 5xx とネットワークエラーのときだけ、指数バックオフで最大 2 回まで再試行する。再試行も e-Gov 全体の流量制限とメトリクスに数えるよう、再試行の処理は流量制限より外側に置く。応答本文が上限を超えたときは、再試行しても結果が変わらないので再試行しない。
- `User-Agent` にはサーバー名、バージョン、リポジトリの URL を入れる。
- 応答本文の大きさに上限（初期値 32 MB）を設ける。
- 1 回のツール呼び出し全体に期限（初期値 60 秒）を設ける。e-Gov への要求の順番待ち（最大 5 秒）、1 回の要求のタイムアウト（30 秒）と最大 2 回の再試行が重なっても、期限を過ぎたらツールのエラーを返す。

## 8. HTTP エンドポイントと設定

| パス | 用途 |
|---|---|
| `POST /mcp` | MCP（Streamable HTTP、ステートレス） |
| `GET /healthz` | 生存確認。プロセスが応答すれば 200 を返す |
| `GET /readyz` | 準備確認。Valkey に接続できなくても 200 を返す（7.1 節のとおり縮退して動くため）。SIGTERM を受けたら 503 を返す |
| `GET /metrics`（別ポート） | Prometheus 形式のメトリクス |

- `POST /mcp` には SDK の `MaxRequestBodyBytes` で要求本文の上限を設ける。
- 設定はすべて環境変数で与える。読み込みには `github.com/caarlos0/env/v11` を使い、設定の構造体のタグに環境変数名と既定値を書く。`VALKEY_ADDR` は必須で、空文字列も受け付けない。Valkey に接続できないときに縮退して動くのは障害への備えで、Valkey を使わない構成は想定しない。
- SIGTERM を受けたら、`/readyz` を 503 にしてから `SHUTDOWN_DELAY` だけ待ち、ロードバランサーが新しい要求を送らなくなってから停止を始める。停止では処理中の要求を最大 10 秒待つ。

| 環境変数 | 既定値 | 内容 |
|---|---|---|
| `LISTEN_ADDR` | `:8080` | MCP と `/healthz`・`/readyz` の待ち受けアドレス |
| `METRICS_ADDR` | `:9090` | メトリクスの待ち受けアドレス |
| `VALKEY_ADDR` | （必須） | Valkey の接続先 |
| `EGOV_BASE_URL` | `https://laws.e-gov.go.jp/api/2` | e-Gov API のベース URL |
| `EGOV_RATE_LIMIT` | `5` | e-Gov への全体の上限（回/秒） |
| `EGOV_CLIENT_RATE_LIMIT` | `2` | e-Gov への要求のクライアント IP ごとの上限（回/秒） |
| `EGOV_CLIENT_RATE_LIMIT_PER_MINUTE` | `20` | e-Gov への要求のクライアント IP ごとの上限（回/分） |
| `EXPECTED_INSTANCES` | `2` | Valkey に接続できないときに、e-Gov 全体の上限を割り振るインスタンス数 |
| `CLIENT_RATE_LIMIT` | `60` | クライアント IP ごとの上限（回/分） |
| `TRUSTED_PROXIES` | （空） | `X-Forwarded-For` を信頼するプロキシの CIDR（カンマ区切り）。ロードバランサーを置くときは必ず設定する |
| `MAX_OUTPUT_CHARS` | `60000` | 本文（`text`）の 1 回の出力の文字数の上限（5.2 節） |
| `LOG_LEVEL` | `info` | ログの出力レベル |
| `TOOL_TIMEOUT` | `60s` | 1 回のツール呼び出し全体の期限 |
| `SHUTDOWN_DELAY` | `5s` | SIGTERM を受けてから停止を始めるまでの待ち時間 |

## 9. 可観測性

- ログは `log/slog` の JSON 形式で標準出力に出す。
  - ツール呼び出しごとに、ツール名、所要時間、エラーを記録する。キャッシュの当否と e-Gov への要求の結果は、メトリクスで数える。
  - 引数のうち、検索語は記録しない。
- メトリクスとして、次の 4 つを出す。
  - ツール別の呼び出し数と所要時間
  - キャッシュの当否
  - e-Gov への要求数と所要時間とエラー数
  - 流量制限で拒否した数

## 10. コードの構成

Clean Architecture に沿って、`internal` を domain、infrastructure、web の 3 層に分ける。依存は外側から内側へだけ向ける。

```mermaid
flowchart LR
  cmd[cmd/sakusaku-roppou] --> web
  cmd --> infrastructure
  web --> domain
  infrastructure --> domain
```

```
cmd/sakusaku-roppou/          エントリーポイント。設定を読み、各層を組み立てて HTTP サーバーを起動する
internal/domain/              法令のモデル（Law、Revision など）と、リポジトリの interface（LawRepository）
internal/domain/lawdoc/       法令本文の木（法令標準 XML の要素）、Markdown への整形、分割、目次の抽出
internal/domain/articlenum/   条番号の正規化（漢数字、「条の」、枝番号）
internal/domain/usecase/      ツールの処理（法令名の解決、本文の取得と分割、目次の絞り込み、asof の検査）
internal/infrastructure/egov/        e-Gov 法令 API のクライアントと、LawRepository の実装（応答の型からモデルへの変換、エラーコードの変換）
internal/infrastructure/cache/       Valkey へのキャッシュと singleflight
internal/infrastructure/ratelimit/   クライアントごとと e-Gov 全体の流量制限（Valkey とインスタンス内の縮退実装）
internal/infrastructure/valkeyconn/  Valkey への接続の保持と、起動時に接続できなかったときの接続し直し
internal/infrastructure/metrics/     Prometheus のメトリクス
internal/web/                 MCP ツールの登録と入出力の型、cursor の符号化、クライアント IP の決定、HTTP ハンドラー
```

- domain はほかの層を import しない。e-Gov の応答の形式（`{tag, attr, children}` の JSON など）は infrastructure で domain のモデルに変換する。
- usecase はリポジトリを `domain.LawRepository` の interface を通して使う。e-Gov 法令 API を別のデータ源（一括ダウンロードを取り込んだデータベースなど）に替えても、usecase と web は変えずに済むようにする。
- web は usecase を interface を通して使い、クライアントごとの流量制限とメトリクスも、web に置いた interface を通して使う。具体的な実装は cmd で組み立てて渡す。
- 出典（`attribution`）、続きの案内（`hint`）、`cursor` は MCP ツールの出力の表現なので、web で作る。
- e-Gov への要求は、e-Gov クライアントの `Fetcher` を包むデコレーターで処理する。外側から、キャッシュ、再試行、e-Gov 全体の流量制限、メトリクス、HTTP の順に包む。
- 層の依存の向きは golangci-lint の depguard で検査する。テストのコードは、fixture を読むために層をまたいでよい。

## 11. テスト

- domain の `lawdoc` と `articlenum` は table testing で検証する。
  - 整形の入力には e-Gov から取得した実際の応答を `testdata/` に保存して使う（民法、表を含む法令、ルビを含む法令など）。整形の結果は、目で確かめた golden ファイルと比べる。
- usecase は `domain.LawRepository` のモックを使い、法令名の解決、本文の分割、目次の絞り込み、`asof` の検査を検証する。
- infrastructure の e-Gov クライアントは `httptest` のサーバーで e-Gov を模して、正常系、エラーコード、再試行を検証する。リポジトリの変換は `Fetcher` のモックに実際の応答を返させて検証する。
- キャッシュと流量制限は、`Store`、`Fetcher`、`Limiter` のモックで検証する。全インスタンスで回数を共有することは、Valkey をテスト用に起動して検証する。
- web は usecase のモックを使い、SDK のクライアントで実際にサーバーへ接続して、ツールの入出力と `outputSchema` への適合を検証する。
- モックは手書きせず、`go.uber.org/mock` の mockgen で interface から生成する。mockgen は `go.mod` の tool として固定し、`go generate` で生成する。

## 12. 開発と配布

- Go と開発ツール（golangci-lint、actionlint、shellcheck、GoReleaser）は、mise で導入して固定する。
- 依存関係は Renovate で更新する。
- GitHub Actions で次のことを行う。
  - CI（`ci.yml`）: PR と main への push で、lint（golangci-lint、`go mod tidy`、actionlint、生成したモックの差分）と、Valkey を立てたテストを動かす。GoReleaser の設定を検査し、公開せずにアーカイブを作れるかも確かめる。
  - イメージ（`image.yml`）: amd64 と arm64 でビルドし、amd64 のイメージを読み取り専用で起動して、`/healthz`、`/readyz`、MCP の `initialize` と `tools/list` を確かめる。main への push では `edge`、タグ（`v*`）では版のタグを付けて `ghcr.io/slashnephy/sakusaku-roppou` に公開する。
    - ビルドと起動の確認はパッケージへの書き込み権限なしで動かし、公開のジョブにだけ書き込み権限を付ける。公開のジョブは PR では動かさない。
  - リリース（`release.yml`）: タグ（`v*`）の push で、GoReleaser が Linux、macOS、Windows の amd64 と arm64 のバイナリを GitHub Releases に公開する。配布するアーカイブには、出所の証明（attestation）を付ける。
  - actions はタグで指定し、コミットは `gh actions-lock` で `.github/workflows/actions.lock` に固定する。
- コンテナイメージは distroless を基にしたマルチステージビルドで作る。
- 版は SemVer（`v1.2.3`）とし、main のコミットにタグを打ってリリースする。バイナリとコンテナイメージには、同じ版を `main.version` として埋め込む。

## 13. 実装者に委ねる事項

- Valkey クライアントライブラリの選定。
- 窓の境目での送りすぎを防ぐ必要が出たら、流量制限を GCRA などに替える。
- Kubernetes マニフェストの形式と置き場所。このリポジトリの範囲に含めるかどうかも含む。
- 整形の細部のうち、第 6 章で定めていないもの。
- `cursor` の符号化形式。5.2 節の要件を満たし、不正な値を検出できればよい。
