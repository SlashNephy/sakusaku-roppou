// Package egov は e-Gov 法令 API Version 2 のクライアントを提供する。
package egov

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

// LawInfo は法令の基本情報 (law_info) である。
type LawInfo struct {
	LawType          string `json:"law_type"`
	LawID            string `json:"law_id"`
	LawNum           string `json:"law_num"`
	LawNumEra        string `json:"law_num_era"`
	LawNumYear       int    `json:"law_num_year"`
	LawNumType       string `json:"law_num_type"`
	LawNumNum        string `json:"law_num_num"`
	PromulgationDate string `json:"promulgation_date"`
}

// RevisionInfo は法令履歴の情報 (revision_info) である。
// e-Gov は値のない文字列を null で返すことがあるので、空文字列として受け取る。
type RevisionInfo struct {
	LawRevisionID                    string `json:"law_revision_id"`
	LawType                          string `json:"law_type"`
	LawTitle                         string `json:"law_title"`
	LawTitleKana                     string `json:"law_title_kana"`
	Abbrev                           string `json:"abbrev"`
	Category                         string `json:"category"`
	Updated                          string `json:"updated"`
	AmendmentPromulgateDate          string `json:"amendment_promulgate_date"`
	AmendmentEnforcementDate         string `json:"amendment_enforcement_date"`
	AmendmentEnforcementComment      string `json:"amendment_enforcement_comment"`
	AmendmentScheduledEnforcementDay string `json:"amendment_scheduled_enforcement_date"`
	AmendmentLawID                   string `json:"amendment_law_id"`
	AmendmentLawTitle                string `json:"amendment_law_title"`
	AmendmentLawNum                  string `json:"amendment_law_num"`
	AmendmentType                    string `json:"amendment_type"`
	RepealStatus                     string `json:"repeal_status"`
	RepealDate                       string `json:"repeal_date"`
	CurrentRevisionStatus            string `json:"current_revision_status"`
}

// LawsResponse は /laws の応答である。
type LawsResponse struct {
	Fetched

	TotalCount int        `json:"total_count"`
	Count      int        `json:"count"`
	NextOffset *int       `json:"next_offset"`
	Laws       []*LawItem `json:"laws"`
}

// LawItem は /laws の応答の 1 件である。
type LawItem struct {
	LawInfo             *LawInfo      `json:"law_info"`
	RevisionInfo        *RevisionInfo `json:"revision_info"`
	CurrentRevisionInfo *RevisionInfo `json:"current_revision_info"`
}

// KeywordResponse は /keyword の応答である。
type KeywordResponse struct {
	Fetched

	TotalCount    int            `json:"total_count"`
	SentenceCount int            `json:"sentence_count"`
	NextOffset    *int           `json:"next_offset"`
	Items         []*KeywordItem `json:"items"`
}

// KeywordItem は /keyword の応答の 1 法令分である。
type KeywordItem struct {
	LawInfo      *LawInfo           `json:"law_info"`
	RevisionInfo *RevisionInfo      `json:"revision_info"`
	Sentences    []*KeywordSentence `json:"sentences"`
}

// KeywordSentence は /keyword で一致した箇所である。
type KeywordSentence struct {
	Position string `json:"position"`
	Text     string `json:"text"`
}

// LawRevisionsResponse は /law_revisions の応答である。
type LawRevisionsResponse struct {
	Fetched

	LawInfo   *LawInfo        `json:"law_info"`
	Revisions []*RevisionInfo `json:"revisions"`
}

// LawDataResponse は /law_data の応答である。
type LawDataResponse struct {
	Fetched

	LawInfo      *LawInfo      `json:"law_info"`
	RevisionInfo *RevisionInfo `json:"revision_info"`
	LawFullText  *FullText     `json:"law_full_text"`
}

// FullText は本文 JSON (json_format=full) である。{tag, attr, children} の木を、domain の lawdoc.Node に読み込む。
type FullText struct {
	Root *lawdoc.Node
}

type rawNode struct {
	Tag      string            `json:"tag"`
	Attr     map[string]string `json:"attr"`
	Children []json.RawMessage `json:"children"`
}

// UnmarshalJSON は本文 JSON を読む。
func (t *FullText) UnmarshalJSON(data []byte) error {
	root, err := decodeNode(data)
	if err != nil {
		return err
	}
	t.Root = root

	return nil
}

// decodeNode は {tag, attr, children} の木と、children に混ざる文字列を読む。
func decodeNode(data []byte) (*lawdoc.Node, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return nil, fmt.Errorf("failed to decode text node: %w", err)
		}

		return &lawdoc.Node{Text: s}, nil
	}

	var raw rawNode
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil, fmt.Errorf("failed to decode element node: %w", err)
	}

	children := make([]*lawdoc.Node, 0, len(raw.Children))
	for _, c := range raw.Children {
		child, err := decodeNode(c)
		if err != nil {
			return nil, err
		}
		children = append(children, child)
	}

	attr := raw.Attr
	if attr == nil {
		attr = map[string]string{}
	}

	return &lawdoc.Node{Tag: raw.Tag, Attr: attr, Children: children}, nil
}

// Fetched は e-Gov から応答を取得した日時である。各応答の型に埋め込む。
type Fetched struct {
	FetchedAt time.Time `json:"-"`
}

func (f *Fetched) setFetchedAt(t time.Time) {
	f.FetchedAt = t
}

type fetchedAtSetter interface {
	setFetchedAt(t time.Time)
}
