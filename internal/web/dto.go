// Package web は MCP ツールの登録と入出力の型、HTTP ハンドラーを提供する。
// ツールの出力は JSON オブジェクトとし、フィールドは足すだけにする (設計書 5.2 節)。
package web

import (
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

// Law は法令の識別情報である。
type Law struct {
	LawID         string `json:"law_id"                    jsonschema:"法令 ID (例: 129AC0000000089)"`
	LawNum        string `json:"law_num"                   jsonschema:"法令番号 (例: 明治二十九年法律第八十九号)"`
	Title         string `json:"title"                     jsonschema:"法令の題名"`
	LawType       string `json:"law_type"                  jsonschema:"法令の種別 (Constitution、Act、CabinetOrder など)"`
	LawRevisionID string `json:"law_revision_id"           jsonschema:"法令履歴 ID。版を固定して本文を取得するときに使う"`
	Asof          string `json:"asof,omitempty"            jsonschema:"取得に使った時点 (YYYY-MM-DD)。asof を指定しなかったとき、または law_revision_id で取得したときは省く"`
	// RevisionStatus と RepealStatus は、返した版が現行の法令かを示す。未来の asof や過去の版を指定したときに、
	// 未施行や過去の版であることを利用者に伝えるために使う。
	RevisionStatus string `json:"revision_status" jsonschema:"版の状態。CurrentEnforced (現在施行されている版)、UnEnforced (未施行の版)、PreviousEnforced (過去の版) など"`
	RepealStatus   string `json:"repeal_status"   jsonschema:"廃止の状態。None は廃止されていない"`
}

// Attribution は出典と加工の旨である (設計書 3.1 節)。
type Attribution struct {
	Source      string `json:"source"       jsonschema:"出典の名称"`
	URL         string `json:"url"          jsonschema:"出典の URL"`
	RetrievedAt string `json:"retrieved_at" jsonschema:"e-Gov から取得した日時 (RFC 3339)"`
	Notice      string `json:"notice"       jsonschema:"加工の旨"`
}

// Page は本文を分割したときの位置である。
type Page struct {
	Part       int    `json:"part"                  jsonschema:"何番目の部分か (1 から数える)"`
	TotalParts int    `json:"total_parts"           jsonschema:"部分の数"`
	NextCursor string `json:"next_cursor,omitempty" jsonschema:"続きを取得するための cursor。続きがなければ省く"`
}

// SearchLawsInput は search_laws の入力である。
type SearchLawsInput struct {
	Title           string   `json:"title,omitempty"            jsonschema:"法令の題名 (部分一致)"`
	LawNum          string   `json:"law_num,omitempty"          jsonschema:"法令番号 (部分一致)"`
	LawType         []string `json:"law_type,omitempty"         jsonschema:"法令の種別 (Constitution、Act、CabinetOrder、ImperialOrder、MinisterialOrdinance、Rule、Misc)"`
	IncludeRepealed bool     `json:"include_repealed,omitempty" jsonschema:"廃止された法令も含めるか (既定 false)"`
	Asof            string   `json:"asof,omitempty"             jsonschema:"法令の時点 (YYYY-MM-DD)。2017-04-01 以降に限る。省略すると現時点。未来の日付を指定すると未施行の版を対象にする"`
	Limit           int      `json:"limit,omitempty"            jsonschema:"件数 (既定 20、最大 100)"`
	Offset          int      `json:"offset,omitempty"           jsonschema:"開始位置"`
}

// LawSummary は search_laws の 1 件である。
type LawSummary struct {
	Law

	TitleKana        string `json:"title_kana"        jsonschema:"題名の読み"`
	PromulgationDate string `json:"promulgation_date" jsonschema:"公布日"`
}

// SearchLawsOutput は search_laws の出力である。
type SearchLawsOutput struct {
	Laws        []*LawSummary `json:"laws"`
	TotalCount  int           `json:"total_count"`
	NextOffset  int           `json:"next_offset,omitempty" jsonschema:"続きを取得するための offset。続きがなければ省く"`
	Attribution *Attribution  `json:"attribution"`
}

// SearchLawTextInput は search_law_text の入力である。
type SearchLawTextInput struct {
	Keyword string   `json:"keyword"            jsonschema:"検索語。空白で区切ると AND 検索になる。ワイルドカード (* は 0 文字以上、? は 1 文字) も使える"`
	LawType []string `json:"law_type,omitempty" jsonschema:"法令の種別"`
	Asof    string   `json:"asof,omitempty"     jsonschema:"法令の時点 (YYYY-MM-DD)。2017-04-01 以降に限る。省略すると現時点。未来の日付を指定すると未施行の版を対象にする"`
	Limit   int      `json:"limit,omitempty"    jsonschema:"一致箇所の件数 (既定 20、最大 100)"`
	Offset  int      `json:"offset,omitempty"   jsonschema:"開始位置"`
}

// LawTextHit は search_law_text の一致箇所である。
type LawTextHit struct {
	Law      *Law   `json:"law"`
	Position string `json:"position" jsonschema:"一致した位置 (e-Gov の position。mainprovision、toc など)"`
	Excerpt  string `json:"excerpt"  jsonschema:"抜粋。一致した語を Markdown の太字で示す"`
}

// SearchLawTextOutput は search_law_text の出力である。
type SearchLawTextOutput struct {
	Hits        []*LawTextHit `json:"hits"`
	TotalCount  int           `json:"total_count"           jsonschema:"一致した法令の数"`
	NextOffset  int           `json:"next_offset,omitempty" jsonschema:"続きを取得するための offset。続きがなければ省く"`
	Attribution *Attribution  `json:"attribution"`
}

// GetLawTOCInput は get_law_toc の入力である。
type GetLawTOCInput struct {
	Law                    string `json:"law"                                jsonschema:"law_id、法令番号、または law_revision_id"`
	IncludeSupplProvisions bool   `json:"include_suppl_provisions,omitempty" jsonschema:"附則 (改正附則を含む) も並べるか (既定 false)"`
	IncludeAppendices      bool   `json:"include_appendices,omitempty"       jsonschema:"別表・様式・付録なども並べるか (既定 false)"`
	Asof                   string `json:"asof,omitempty" jsonschema:"法令の時点 (YYYY-MM-DD)。2017-04-01 以降に限る。省略すると現時点。未来の日付を指定すると未施行の版を対象にする"`
}

// GetLawTOCOutput は get_law_toc の出力である。
type GetLawTOCOutput struct {
	Law         *Law              `json:"law"`
	TOC         []*lawdoc.TOCNode `json:"toc"`
	Attribution *Attribution      `json:"attribution"`
}

// GetLawTextInput は get_law_text の入力である。
type GetLawTextInput struct {
	Law                            string `json:"law,omitempty"                            jsonschema:"law_id、法令番号、または law_revision_id。cursor を指定しないときは必須"`
	Elm                            string `json:"elm,omitempty"                            jsonschema:"取得する要素 (例: MainProvision-Article_709、MainProvision-Part_1-Chapter_1、SupplProvision[1]、AppdxTable[1])。省略すると全文"`
	Asof                           string `json:"asof,omitempty"                           jsonschema:"法令の時点 (YYYY-MM-DD)。2017-04-01 以降に限る。省略すると現時点。未来の日付を指定すると未施行の版を対象にする"`
	IncludeAmendmentSupplProvision bool   `json:"include_amendment_suppl_provision,omitempty" jsonschema:"全文を取得するとき、改正附則も含めるか (既定 false)"`
	Cursor                         string `json:"cursor,omitempty"                         jsonschema:"続きを取得するための cursor。指定すると、ほかの入力は無視する"`
}

// GetLawTextOutput は get_law_text の出力である。
type GetLawTextOutput struct {
	Law         *Law         `json:"law"`
	Elm         string       `json:"elm,omitempty"`
	Text        string       `json:"text"           jsonschema:"本文 (Markdown)"`
	Page        *Page        `json:"page"`
	Hint        string       `json:"hint,omitempty" jsonschema:"続きの取得方法などの案内"`
	Attribution *Attribution `json:"attribution"`
}

// GetArticleInput は get_article の入力である。
type GetArticleInput struct {
	Law       string `json:"law"                 jsonschema:"法令の題名、law_id、または法令番号"`
	Article   string `json:"article"             jsonschema:"条番号 (709、709条、第七百九条、398条の2 など)"`
	Paragraph int    `json:"paragraph,omitempty" jsonschema:"項番号"`
	Item      int    `json:"item,omitempty"      jsonschema:"号番号 (paragraph と一緒に指定する)"`
	ItemNum   string `json:"item_num,omitempty"  jsonschema:"号番号を文字列で指定する。「8の2」のような枝番号のある号に使う。item とは一緒に指定しない"`
	Asof      string `json:"asof,omitempty"      jsonschema:"法令の時点 (YYYY-MM-DD)。2017-04-01 以降に限る。省略すると現時点。未来の日付を指定すると未施行の版を対象にする"`
}

// 条文の取得結果の状態。
const (
	StatusFound       = "found"
	StatusAmbiguous   = "ambiguous"
	StatusNotFound    = "not_found"
	StatusLawNotFound = "law_not_found"
)

// ArticleHeading は条の見出しである。
type ArticleHeading struct {
	Title   string `json:"title"   jsonschema:"条名 (例: 第七百九条)"`
	Caption string `json:"caption" jsonschema:"条の見出し (例: （不法行為による損害賠償）)。なければ空"`
}

// GetArticleOutput は get_article の出力である。
type GetArticleOutput struct {
	Status      string          `json:"status"                jsonschema:"found、ambiguous (法令を一意に定められない)、not_found (条がない)、law_not_found (法令がない) のいずれか"`
	Law         *Law            `json:"law,omitempty"`
	Elm         string          `json:"elm,omitempty"`
	Article     *ArticleHeading `json:"article,omitempty"`
	Text        string          `json:"text,omitempty"        jsonschema:"条文 (Markdown)"`
	Page        *Page           `json:"page,omitempty"`
	Hint        string          `json:"hint,omitempty"`
	Candidates  []*Law          `json:"candidates,omitempty"  jsonschema:"status が ambiguous のときの候補"`
	Attribution *Attribution    `json:"attribution"`
}

// ListRevisionsInput は list_revisions の入力である。
type ListRevisionsInput struct {
	Law   string `json:"law"             jsonschema:"law_id または法令番号"`
	Limit int    `json:"limit,omitempty" jsonschema:"件数 (既定 20)"`
}

// Revision は改正履歴の 1 件である。
type Revision struct {
	LawRevisionID            string `json:"law_revision_id"`
	AmendmentEnforcementDate string `json:"amendment_enforcement_date" jsonschema:"施行日"`
	AmendmentLawTitle        string `json:"amendment_law_title"        jsonschema:"改正法令の題名"`
	AmendmentLawNum          string `json:"amendment_law_num"          jsonschema:"改正法令の法令番号"`
	IsCurrent                bool   `json:"is_current"                 jsonschema:"現在施行されている版か"`
	Status                   string `json:"status"                     jsonschema:"e-Gov の current_revision_status (CurrentEnforced、UnEnforced、PreviousEnforced など)"`
}

// ListRevisionsOutput は list_revisions の出力である。
type ListRevisionsOutput struct {
	Law         *Law         `json:"law"`
	Revisions   []*Revision  `json:"revisions"`
	TotalCount  int          `json:"total_count"`
	Attribution *Attribution `json:"attribution"`
}
