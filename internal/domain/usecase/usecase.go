// Package usecase は MCP ツールの処理を行う。法令のデータ源は domain.LawRepository を通して使う。
package usecase

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/articlenum"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
)

const (
	defaultLimit      = 20
	maxLimit          = 100
	maxCandidates     = 10
	resolveSearchSize = 100
)

// minAsof は法令の時点の下限である。e-Gov 法令 API は、これより前の時点のデータを持たない。
const minAsof = "2017-04-01"

// 入力の誤りを示すエラー。web はこれらを入力の誤りとして利用者に伝える。
var (
	ErrInvalidInput = errors.New("invalid input")
	// ErrPartOutOfRange は本文の部分の番号が、分割した数を超えていることを示す。
	ErrPartOutOfRange = errors.New("part is out of range")
)

func invalidInput(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidInput, fmt.Sprintf(format, args...))
}

// validateAsof は法令の時点の形式と下限を検査する。データ源への無駄な要求を省くため、呼ぶ前に検査する。
func validateAsof(asof string) error {
	if asof == "" {
		return nil
	}
	if _, err := time.Parse(time.DateOnly, asof); err != nil {
		return invalidInput("asof must be a date in YYYY-MM-DD format: %q", asof)
	}
	// 同じ形式の日付は、文字列の順序が日付の順序と一致する。
	if asof < minAsof {
		return invalidInput("asof must be %s or later because e-Gov API has no law data before that date: %q", minAsof, asof)
	}

	return nil
}

func clampLimit(limit int) int {
	if limit <= 0 {
		return defaultLimit
	}

	return min(limit, maxLimit)
}

// Service は MCP ツールの処理を行う。
type Service struct {
	repo     domain.LawRepository
	maxChars int
}

// NewService は Service を作る。maxChars は本文の 1 回の出力の上限 (文字数) である。
func NewService(repo domain.LawRepository, maxChars int) *Service {
	return &Service{repo: repo, maxChars: maxChars}
}

// MaxChars は本文の 1 回の出力の上限 (文字数) を返す。
func (s *Service) MaxChars() int {
	return s.maxChars
}

// SearchLaws は法令を題名・法令番号・種別などで探す。
func (s *Service) SearchLaws(ctx context.Context, q *domain.SearchLawsQuery) (*domain.SearchLawsResult, error) {
	if q.Title == "" && q.LawNum == "" && len(q.LawTypes) == 0 {
		return nil, invalidInput("specify at least one of title, law_num or law_type")
	}
	if err := validateAsof(q.Asof); err != nil {
		return nil, err
	}
	query := *q
	query.Limit = clampLimit(q.Limit)

	return s.repo.SearchLaws(ctx, &query)
}

// SearchLawText は法令の本文を全文検索する。
func (s *Service) SearchLawText(ctx context.Context, q *domain.SearchTextQuery) (*domain.SearchTextResult, error) {
	if strings.TrimSpace(q.Keyword) == "" {
		return nil, invalidInput("keyword is required")
	}
	if err := validateAsof(q.Asof); err != nil {
		return nil, err
	}
	query := *q
	query.Limit = clampLimit(q.Limit)

	return s.repo.SearchText(ctx, &query)
}

// TOCParams は目次の取得条件である。
type TOCParams struct {
	Law                    string
	Asof                   string
	IncludeSupplProvisions bool
	IncludeAppendices      bool
}

// TOCResult は目次である。
type TOCResult struct {
	domain.Fetched

	Law *domain.Law
	TOC []*lawdoc.TOCNode
}

// GetLawTOC は法令の目次を返す。附則と別表などは、指定したときだけ含める。
func (s *Service) GetLawTOC(ctx context.Context, p *TOCParams) (*TOCResult, error) {
	if p.Law == "" {
		return nil, invalidInput("law is required")
	}
	if err := validateAsof(p.Asof); err != nil {
		return nil, err
	}
	// 附則を [n] の順番で指定する elm が get_law_text と一致するよう、改正附則を省かずに全文を取得する。
	doc, err := s.repo.GetDocument(ctx, &domain.DocumentQuery{Law: p.Law, Asof: p.Asof})
	if err != nil {
		return nil, err
	}

	toc := []*lawdoc.TOCNode{}
	for _, n := range lawdoc.ExtractTOC(doc.Root) {
		switch {
		case n.Kind == lawdoc.KindSupplProvision && !p.IncludeSupplProvisions:
			continue
		case lawdoc.IsAppendixKind(n.Kind) && !p.IncludeAppendices:
			continue
		}
		toc = append(toc, n)
	}

	return &TOCResult{Fetched: doc.Fetched, Law: doc.Law, TOC: toc}, nil
}

// TextParams は本文の取得条件である。
type TextParams struct {
	Law  string
	Elm  string
	Asof string
	// IncludeAmendmentSupplProvision は、全文を取得するときに改正附則も含めるかである。
	IncludeAmendmentSupplProvision bool
	// Part は 0 から数えた部分の番号である。
	Part int
}

// TextResult は本文の 1 部分である。
type TextResult struct {
	domain.Fetched

	Law        *domain.Law
	Elm        string
	Text       string
	Part       int // 0 から数えた番号
	TotalParts int
}

// HasNext は続きの部分があるかを返す。
func (r *TextResult) HasNext() bool {
	return r.Part+1 < r.TotalParts
}

// GetLawText は法令本文の全体、または elm で指定した一部を、分割した p.Part 番目の部分として返す。
func (s *Service) GetLawText(ctx context.Context, p *TextParams) (*TextResult, error) {
	if p.Law == "" {
		return nil, invalidInput("law is required")
	}
	if err := validateAsof(p.Asof); err != nil {
		return nil, err
	}
	doc, err := s.repo.GetDocument(ctx, &domain.DocumentQuery{
		Law:  p.Law,
		Elm:  p.Elm,
		Asof: p.Asof,
		// 附則を [n] の順番で指定するときに順番が変わらないよう、elm を指定したときは改正附則を省かない。
		OmitAmendmentSupplProvision: p.Elm == "" && !p.IncludeAmendmentSupplProvision,
	})
	if errors.Is(err, domain.ErrElementNotFound) {
		return nil, invalidInput("element %q is not found in the law. Use get_law_toc to find a valid elm", p.Elm)
	}
	if err != nil {
		return nil, err
	}

	return s.page(doc, p.Elm, p.Part)
}

// ArticleParams は条文の取得条件である。
type ArticleParams struct {
	// Law は法令の題名、law_id、法令番号のいずれかである。
	Law       string
	Article   string
	Paragraph int
	Item      int
	Asof      string
}

// ArticleStatus は条文の取得結果の状態である。
type ArticleStatus string

// 条文の取得結果の状態。
const (
	ArticleFound       ArticleStatus = "found"
	ArticleAmbiguous   ArticleStatus = "ambiguous"
	ArticleNotFound    ArticleStatus = "not_found"
	ArticleLawNotFound ArticleStatus = "law_not_found"
)

// ArticleHeading は条の見出しである。
type ArticleHeading struct {
	Title   string
	Caption string
}

// ArticleResult は条文の取得結果である。
type ArticleResult struct {
	domain.Fetched

	Status     ArticleStatus
	Law        *domain.Law     // found と not_found のとき
	Elm        string          // データ源に渡した要素の指定
	Heading    *ArticleHeading // found で、条全体を取得したときだけ
	Text       *TextResult     // found のとき
	Candidates []*domain.Law   // ambiguous のとき
}

// lawIDPattern は law_id (例: 129AC0000000089、321CONSTITUTION) の形である。
var lawIDPattern = regexp.MustCompile(`^\d{3}[A-Z]{2,}[0-9A-Z]*$`)

// lawNumPattern は法令番号 (例: 明治二十九年法律第八十九号、昭和二十一年憲法) の形である。
var lawNumPattern = regexp.MustCompile(`^(明治|大正|昭和|平成|令和).+年.*(第.+号|憲法)$`)

// GetArticle は法令名と条番号で条文を引く。法令を一意に定められなければ、本文を取得せずに候補を返す。
func (s *Service) GetArticle(ctx context.Context, p *ArticleParams) (*ArticleResult, error) {
	if p.Law == "" || p.Article == "" {
		return nil, invalidInput("law and article are required")
	}
	num, err := articlenum.Normalize(p.Article)
	if err != nil {
		return nil, invalidInput("article %q is not a valid article number", p.Article)
	}
	if p.Item > 0 && p.Paragraph <= 0 {
		return nil, invalidInput("paragraph is required when item is specified")
	}
	if err := validateAsof(p.Asof); err != nil {
		return nil, err
	}

	target := strings.TrimSpace(p.Law)
	if !lawIDPattern.MatchString(target) && !lawNumPattern.MatchString(target) {
		id, unresolved, err := s.resolveLawTitle(ctx, target, p.Asof)
		if err != nil || unresolved != nil {
			return unresolved, err
		}
		target = id
	}

	elm := "MainProvision-Article_" + num
	if p.Paragraph > 0 {
		elm += "-Paragraph_" + strconv.Itoa(p.Paragraph)
	}
	if p.Item > 0 {
		elm += "-Item_" + strconv.Itoa(p.Item)
	}

	doc, err := s.repo.GetDocument(ctx, &domain.DocumentQuery{Law: target, Elm: elm, Asof: p.Asof})
	if errors.Is(err, domain.ErrElementNotFound) {
		return s.articleNotFound(ctx, target, elm)
	}
	if err != nil {
		return nil, err
	}

	text, err := s.page(doc, elm, 0)
	if err != nil {
		return nil, err
	}

	return &ArticleResult{
		Fetched: doc.Fetched,
		Status:  ArticleFound,
		Law:     doc.Law,
		Elm:     elm,
		Heading: articleHeading(doc.Root),
		Text:    text,
	}, nil
}

// articleHeading は取得した条の見出しを返す。項や号を取得したときは、条の見出しは本文にないので nil にする。
func articleHeading(n *lawdoc.Node) *ArticleHeading {
	if n.Tag != "Article" {
		return nil
	}
	h := new(ArticleHeading)
	if t := n.Child("ArticleTitle"); t != nil {
		h.Title = t.PlainText()
	}
	if c := n.Child("ArticleCaption"); c != nil {
		h.Caption = c.PlainText()
	}

	return h
}

// ListRevisions は法令の改正履歴を新しい順に、limit 件まで返す。
func (s *Service) ListRevisions(ctx context.Context, law string, limit int) (*domain.RevisionsResult, int, error) {
	if law == "" {
		return nil, 0, invalidInput("law is required")
	}
	res, err := s.repo.ListRevisions(ctx, law)
	if err != nil {
		return nil, 0, err
	}
	if limit <= 0 {
		limit = defaultLimit
	}
	total := len(res.Revisions)
	limited := *res
	limited.Revisions = res.Revisions[:min(limit, total)]

	return &limited, total, nil
}

func (s *Service) page(doc *domain.Document, elm string, part int) (*TextResult, error) {
	parts := lawdoc.Split(lawdoc.Render(doc.Root), s.maxChars)
	if part < 0 || part >= len(parts) {
		return nil, ErrPartOutOfRange
	}

	return &TextResult{
		Fetched:    doc.Fetched,
		Law:        doc.Law,
		Elm:        elm,
		Text:       parts[part],
		Part:       part,
		TotalParts: len(parts),
	}, nil
}

// articleNotFound は、法令は定まったが条がないときの結果を作る。結果に法令を示すため、法令の情報を取り直す。
func (s *Service) articleNotFound(ctx context.Context, target, elm string) (*ArticleResult, error) {
	out := &ArticleResult{Status: ArticleNotFound, Elm: elm, FetchedAt: time.Now()}
	if res, err := s.repo.ListRevisions(ctx, target); err == nil {
		out.Law = res.Law
		out.Fetched = res.Fetched
	}

	return out, nil
}

// resolveLawTitle は題名から法令を一意に定め、その law_id を返す。
// 定まらなければ、結果 (ambiguous か law_not_found) を返す。
// 利用者が指定した法令と異なる法令を、黙って選んではならない (例: 「民法」を「民法施行法」に解決しない)。
func (s *Service) resolveLawTitle(ctx context.Context, title, asof string) (string, *ArticleResult, error) {
	res, err := s.repo.SearchLaws(ctx, &domain.SearchLawsQuery{Title: title, Asof: asof, Limit: resolveSearchSize})
	if err != nil {
		return "", nil, err
	}

	exact := []*domain.LawSummary{}
	for _, l := range res.Laws {
		if l.Title == title {
			exact = append(exact, l)
		}
	}
	switch {
	case len(exact) == 1:
		return exact[0].ID, nil, nil
	case len(exact) == 0 && len(res.Laws) == 1:
		return res.Laws[0].ID, nil, nil
	case len(res.Laws) == 0:
		return "", &ArticleResult{Fetched: res.Fetched, Status: ArticleLawNotFound}, nil
	}

	// 完全一致が複数あれば、その中から選ばせる。なければ部分一致の候補から選ばせる。
	pool := exact
	if len(pool) == 0 {
		pool = res.Laws
	}
	candidates := make([]*domain.Law, 0, min(len(pool), maxCandidates))
	for _, l := range pool[:min(len(pool), maxCandidates)] {
		candidates = append(candidates, &l.Law)
	}

	return "", &ArticleResult{Fetched: res.Fetched, Status: ArticleAmbiguous, Candidates: candidates}, nil
}
