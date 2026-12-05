// Package domain は法令のモデルと、法令のデータ源を表すリポジトリの interface を定義する。
// ほかの層を import しない。
package domain

import (
	"errors"
	"regexp"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

// Law は法令の識別情報である。
type Law struct {
	ID         string // 法令 ID (例: 129AC0000000089)
	Num        string // 法令番号 (例: 明治二十九年法律第八十九号)
	Title      string // 題名
	Type       string // 種別 (Constitution、Act、CabinetOrder など)
	RevisionID string // 法令履歴 ID。版を表す
	// RevisionStatus は版の状態である (CurrentEnforced は現在施行されている版、UnEnforced は未施行の版、
	// PreviousEnforced は過去の版)。未来の asof や過去の版を指定したとき、現行の版でないことを示す。
	RevisionStatus string
	RepealStatus   string // 廃止の状態。None は廃止されていない
}

// revisionIDPattern は法令履歴 ID (例: 129AC0000000089_20260624_508AC0000000045) の形である。
var revisionIDPattern = regexp.MustCompile(`^[0-9A-Za-z]+_\d{8}_[0-9A-Za-z]+$`)

// IsRevisionID は s が法令履歴 ID の形かを返す。法令履歴 ID で取得するときは、版が決まるので asof を使わない。
func IsRevisionID(s string) bool {
	return revisionIDPattern.MatchString(s)
}

// LawSummary は法令の検索結果の 1 件である。
type LawSummary struct {
	Law

	TitleKana        string
	PromulgationDate string
}

// Revision は改正履歴の 1 件である。
type Revision struct {
	RevisionID        string
	EnforcementDate   string
	AmendmentLawTitle string
	AmendmentLawNum   string
	// Status は版の状態である (CurrentEnforced、UnEnforced、PreviousEnforced など)。
	Status string
}

// RevisionStatusCurrent は現在施行されている版の状態である。
const RevisionStatusCurrent = "CurrentEnforced"

// IsCurrent は現在施行されている版かを返す。
func (r *Revision) IsCurrent() bool {
	return r.Status == RevisionStatusCurrent
}

// TextHit は本文の全文検索で一致した箇所である。
type TextHit struct {
	Law      *Law
	Position string // 一致した位置 (mainprovision、caption、toc など)
	Excerpt  string // 抜粋。一致した語を Markdown の太字で示す
}

// Fetched はデータ源から取得した日時である。キャッシュから返したときも、元の取得日時にする。
type Fetched struct {
	FetchedAt time.Time
}

// SearchLawsQuery は法令の検索条件である。
type SearchLawsQuery struct {
	LawID           string
	Title           string
	LawNum          string
	LawTypes        []string
	IncludeRepealed bool
	Asof            string
	Limit           int
	Offset          int
}

// SearchLawsResult は法令の検索結果である。
type SearchLawsResult struct {
	Fetched

	Laws       []*LawSummary
	TotalCount int
	// NextOffset は続きを取得するための offset である。続きがなければ 0 にする。
	NextOffset int
}

// SearchTextQuery は本文の全文検索の条件である。
type SearchTextQuery struct {
	Keyword  string
	LawTypes []string
	Asof     string
	Limit    int
	Offset   int
}

// SearchTextResult は本文の全文検索の結果である。
type SearchTextResult struct {
	Fetched

	Hits       []*TextHit
	TotalCount int
	NextOffset int
}

// DocumentQuery は法令本文の取得条件である。
type DocumentQuery struct {
	// Law は law_id、法令番号、law_revision_id のいずれかである。
	Law  string
	Elm  string
	Asof string
	// OmitAmendmentSupplProvision は改正附則を省くかである。
	OmitAmendmentSupplProvision bool
}

// Document は法令本文である。Root は取得した要素 (全文なら Law 要素) である。
type Document struct {
	Fetched

	Law  *Law
	Root *lawdoc.Node
}

// RevisionsResult は法令の改正履歴である。
type RevisionsResult struct {
	Fetched

	Law       *Law
	Revisions []*Revision // 新しい順
}

// リポジトリが返すエラー。
var (
	// ErrLawNotFound は指定した法令がないことを示す。
	ErrLawNotFound = errors.New("law not found")
	// ErrElementNotFound は指定した要素 (elm) が法令本文にないことを示す。
	ErrElementNotFound = errors.New("element not found in the law")
	// ErrUnavailable はデータ源が一時的に使えないことを示す。
	ErrUnavailable = errors.New("law data source is temporarily unavailable")
)
