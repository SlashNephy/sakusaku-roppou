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

// jstOffset は日本標準時の UTC からの時差 (秒) である。法令の施行日は日本の日付で決まる。
// コンテナに時刻帯のデータがなくても動くよう、固定の時差で表す。
const jstOffset = 9 * 60 * 60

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
	now      func() time.Time
}

// Option は Service の設定を変える。
type Option func(*Service)

// WithNow は現在時刻を返す関数を差し替える。テストで日付を固定するために使う。
func WithNow(now func() time.Time) Option {
	return func(s *Service) {
		s.now = now
	}
}

// NewService は Service を作る。maxChars は本文の 1 回の出力の上限 (文字数) である。
func NewService(repo domain.LawRepository, maxChars int, opts ...Option) *Service {
	s := &Service{repo: repo, maxChars: maxChars, now: time.Now}
	for _, opt := range opts {
		opt(s)
	}

	return s
}

// MaxChars は本文の 1 回の出力の上限 (文字数) を返す。
func (s *Service) MaxChars() int {
	return s.maxChars
}

// appliedAsof は結果に示す時点を返す。法令履歴 ID で取得したときは時点を使わないので、空にする。
func appliedAsof(law, asof string) string {
	if domain.IsRevisionID(law) {
		return ""
	}

	return asof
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
	query.Asof = s.fetchAsof("", q.Asof)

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
	query.Asof = s.fetchAsof("", q.Asof)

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
	// Asof は取得に使った時点である。指定しなかったとき、または法令履歴 ID で取得したときは空である。
	Asof string
	TOC  []*lawdoc.TOCNode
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
	doc, err := s.repo.GetDocument(ctx, &domain.DocumentQuery{Law: p.Law, Asof: s.fetchAsof(p.Law, p.Asof)})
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

	return &TOCResult{Fetched: doc.Fetched, Law: doc.Law, Asof: appliedAsof(p.Law, p.Asof), TOC: toc}, nil
}

// TextParams は本文の取得条件である。
type TextParams struct {
	Law  string
	Elm  string
	Asof string
	// FetchAsof は、続きを取得するときに、最初の取得と同じ時点で取得するための日付である。
	// 空なら Asof (省略されていれば今日の日付) で取得する。
	FetchAsof string
	// PinRevisionID は、続きを取得するときに固定する版である。Law と FetchAsof で取得した版が違えば
	// (取得の間に法令が改正された)、この版を取得し直す。
	PinRevisionID string
	// IncludeAmendmentSupplProvision は、全文を取得するときに改正附則も含めるかである。
	IncludeAmendmentSupplProvision bool
	// Part は 0 から数えた部分の番号である。
	Part int
}

// TextResult は本文の 1 部分である。
type TextResult struct {
	domain.Fetched

	Law *domain.Law
	// Asof は取得に使った時点である。指定しなかったとき、または法令履歴 ID で取得したときは空である。
	Asof string
	// FetchAsof はデータ源に渡した時点である。続きを同じ条件で取得するために使う。
	FetchAsof  string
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
	fetchAsof := p.FetchAsof
	if fetchAsof == "" {
		fetchAsof = s.fetchAsof(p.Law, p.Asof)
	}
	query := &domain.DocumentQuery{
		Law:  p.Law,
		Elm:  p.Elm,
		Asof: fetchAsof,
		// 附則を [n] の順番で指定するときに順番が変わらないよう、elm を指定したときは改正附則を省かない。
		OmitAmendmentSupplProvision: p.Elm == "" && !p.IncludeAmendmentSupplProvision,
	}
	doc, err := s.repo.GetDocument(ctx, query)
	// 続きは、最初の取得と同じ条件で取得してキャッシュに当てる。版が変わっていれば、固定した版を取得し直す。
	if err == nil && p.PinRevisionID != "" && doc.Law.RevisionID != p.PinRevisionID {
		pinned := *query
		pinned.Law, pinned.Asof = p.PinRevisionID, ""
		doc, err = s.repo.GetDocument(ctx, &pinned)
	}
	if errors.Is(err, domain.ErrElementNotFound) {
		return nil, invalidInput("element %q is not found in the law. Use get_law_toc to find a valid elm", p.Elm)
	}
	if err != nil {
		return nil, err
	}

	res, err := s.page(doc, p.Elm, p.Part)
	if err != nil {
		return nil, err
	}
	res.Asof = appliedAsof(p.Law, p.Asof)
	res.FetchAsof = fetchAsof

	return res, nil
}

// ArticleParams は条文の取得条件である。
type ArticleParams struct {
	// Law は法令の題名、law_id、法令番号、法令履歴 ID のいずれかである。
	Law       string
	Article   string
	Paragraph int
	Item      int
	// ItemNum は号番号を文字列で指定する。「8の2」のような枝番号のある号を指定するときに使う。
	ItemNum string
	Asof    string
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

	Status ArticleStatus
	Law    *domain.Law // found と not_found のとき
	// LawRef は本文の取得に使った法令の指定である (題名を指定したときは、解決した law_id)。
	// 続きを最初と同じ条件で取得し、キャッシュに当てるために使う。
	LawRef string
	// Asof は取得に使った時点である。指定しなかったとき、または法令履歴 ID で取得したときは空である。
	Asof       string
	Elm        string          // データ源に渡した要素の指定
	Heading    *ArticleHeading // found で、条全体を取得したときだけ
	Text       *TextResult     // found のとき
	Candidates []*domain.Law   // ambiguous のとき
}

// lawIDPattern は law_id (例: 129AC0000000089、321CONSTITUTION) の形である。
var lawIDPattern = regexp.MustCompile(`^\d{3}[A-Z]{2,}[0-9A-Z]*$`)

// lawNumPattern は法令番号 (例: 明治二十九年法律第八十九号、昭和二十一年憲法) の形である。
var lawNumPattern = regexp.MustCompile(`^(明治|大正|昭和|平成|令和).+年.*(第.+号|憲法)$`)

// isLawRef は、題名で探さずにそのままデータ源に渡せる法令の指定かを返す。
func isLawRef(s string) bool {
	return lawIDPattern.MatchString(s) || lawNumPattern.MatchString(s) || domain.IsRevisionID(s)
}

// articleElm は条番号、項番号、号番号から elm を組み立てる。
func articleElm(p *ArticleParams) (string, error) {
	num, err := articlenum.Normalize(p.Article)
	if err != nil {
		return "", invalidInput("article %q is not a valid article number", p.Article)
	}
	if p.Item > 0 && p.ItemNum != "" {
		return "", invalidInput("specify either item or item_num, not both")
	}
	item := ""
	switch {
	case p.Item > 0:
		item = strconv.Itoa(p.Item)
	case p.ItemNum != "":
		item, err = articlenum.NormalizeItem(p.ItemNum)
		if err != nil {
			return "", invalidInput("item_num %q is not a valid item number", p.ItemNum)
		}
	}
	if item != "" && p.Paragraph <= 0 {
		return "", invalidInput("paragraph is required when item is specified")
	}

	elm := "MainProvision-Article_" + num
	if p.Paragraph > 0 {
		elm += "-Paragraph_" + strconv.Itoa(p.Paragraph)
	}
	if item != "" {
		elm += "-Item_" + item
	}

	return elm, nil
}

// GetArticle は法令名と条番号で条文を引く。法令を一意に定められなければ、本文を取得せずに候補を返す。
func (s *Service) GetArticle(ctx context.Context, p *ArticleParams) (*ArticleResult, error) {
	if p.Law == "" || p.Article == "" {
		return nil, invalidInput("law and article are required")
	}
	elm, err := articleElm(p)
	if err != nil {
		return nil, err
	}
	if err := validateAsof(p.Asof); err != nil {
		return nil, err
	}

	target := strings.TrimSpace(p.Law)
	fetchAsof := s.fetchAsof(target, p.Asof)
	if !isLawRef(target) {
		id, unresolved, err := s.resolveLawTitle(ctx, target, fetchAsof)
		if err != nil || unresolved != nil {
			return unresolved, err
		}
		target = id
	}

	doc, err := s.repo.GetDocument(ctx, &domain.DocumentQuery{Law: target, Elm: elm, Asof: fetchAsof})
	if errors.Is(err, domain.ErrElementNotFound) {
		return s.articleNotFound(ctx, target, elm, appliedAsof(target, p.Asof), fetchAsof)
	}
	if err != nil {
		return nil, err
	}

	text, err := s.page(doc, elm, 0)
	if err != nil {
		return nil, err
	}
	text.Asof = appliedAsof(target, p.Asof)
	text.FetchAsof = fetchAsof

	return &ArticleResult{
		Fetched: doc.Fetched,
		Status:  ArticleFound,
		Law:     doc.Law,
		LawRef:  target,
		Asof:    text.Asof,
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

// ListRevisions は法令の改正履歴を新しい順に、limit 件 (最大 100 件) まで返す。
func (s *Service) ListRevisions(ctx context.Context, law string, limit int) (*domain.RevisionsResult, int, error) {
	if law == "" {
		return nil, 0, invalidInput("law is required")
	}
	res, err := s.repo.ListRevisions(ctx, law)
	if err != nil {
		return nil, 0, err
	}
	total := len(res.Revisions)
	limited := *res
	limited.Revisions = res.Revisions[:min(clampLimit(limit), total)]

	return &limited, total, nil
}

// fetchAsof はデータ源に渡す時点を返す。
// 省略されたときは今日の日付を明示して渡す。データ源の応答をキャッシュするとき、改正の施行日をまたいで
// 古い版を「現時点の法令」として返さないよう、キャッシュのキーに日付を含めるためである。
// 法令履歴 ID で取得するときは版が決まるので、時点は渡さない。
func (s *Service) fetchAsof(law, asof string) string {
	if domain.IsRevisionID(law) {
		return ""
	}
	if asof != "" {
		return asof
	}

	return s.now().In(time.FixedZone("JST", jstOffset)).Format(time.DateOnly)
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

// lawFromRef は、法令の情報を取り直せなかったときに、指定された法令の形に応じて Law の項目を埋める。
func lawFromRef(ref string) *domain.Law {
	switch {
	case domain.IsRevisionID(ref):
		return &domain.Law{ID: strings.SplitN(ref, "_", 2)[0], RevisionID: ref}
	case lawIDPattern.MatchString(ref):
		return &domain.Law{ID: ref}
	default:
		return &domain.Law{Num: ref}
	}
}

// articleNotFound は、法令は定まったが条がないときの結果を作る。
// 条がないときのデータ源の応答には法令の情報がないので、同じ時点の法令の情報を取り直す。
// 取り直せなくても、少なくとも法令の指定は返す。
func (s *Service) articleNotFound(ctx context.Context, target, elm, asof, fetchAsof string) (*ArticleResult, error) {
	out := &ArticleResult{
		FetchedAt: s.now(),
		Status:    ArticleNotFound,
		Law:       lawFromRef(target),
		LawRef:    target,
		Asof:      asof,
		Elm:       elm,
	}

	// 法令の情報を取り直せなくても、条がないという結果は返す。
	if domain.IsRevisionID(target) {
		if res, err := s.repo.ListRevisions(ctx, strings.SplitN(target, "_", 2)[0]); err == nil {
			for _, r := range res.Revisions {
				if r.RevisionID == target {
					law := *res.Law
					law.RevisionID, law.RevisionStatus = r.RevisionID, r.Status
					out.Law, out.Fetched = &law, res.Fetched
				}
			}
		}

		return out, nil
	}

	q := &domain.SearchLawsQuery{Asof: fetchAsof, IncludeRepealed: true, Limit: maxLimit}
	if lawIDPattern.MatchString(target) {
		q.LawID = target
	} else {
		q.LawNum = target
	}
	if res, err := s.repo.SearchLaws(ctx, q); err == nil {
		for _, l := range res.Laws {
			if l.ID == target || l.Num == target {
				out.Law, out.Fetched = &l.Law, res.Fetched

				break
			}
		}
	}

	return out, nil
}

// resolveLawTitle は題名から法令を一意に定め、その law_id を返す。
// 定まらなければ、結果 (ambiguous か law_not_found) を返す。
// 利用者が指定した法令と異なる法令を、黙って選んではならない (例: 「民法」を「民法施行法」に解決しない)。
// 部分一致が resolveSearchSize 件を超えて完全一致を見落としても、候補を返すだけで、別の法令は選ばない。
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
