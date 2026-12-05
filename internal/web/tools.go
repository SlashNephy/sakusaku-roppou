package web

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/lawdoc"
	"github.com/SlashNephy/sakusaku-roppou/internal/domain/usecase"
)

//go:generate go tool mockgen -source=tools.go -destination=mock/tools.go -package=mock

// LawService は MCP ツールの処理である。usecase.Service が満たす。
type LawService interface {
	MaxChars() int
	SearchLaws(ctx context.Context, q *domain.SearchLawsQuery) (*domain.SearchLawsResult, error)
	SearchLawText(ctx context.Context, q *domain.SearchTextQuery) (*domain.SearchTextResult, error)
	GetLawTOC(ctx context.Context, p *usecase.TOCParams) (*usecase.TOCResult, error)
	GetLawText(ctx context.Context, p *usecase.TextParams) (*usecase.TextResult, error)
	GetArticle(ctx context.Context, p *usecase.ArticleParams) (*usecase.ArticleResult, error)
	ListRevisions(ctx context.Context, law string, limit int) (*domain.RevisionsResult, int, error)
}

var _ LawService = new(usecase.Service)

const (
	attributionSource = "e-Gov 法令検索"
	attributionNotice = "e-Gov 法令検索のデータをもとに、さくさく六法が整形"
	egovTopURL        = "https://laws.e-gov.go.jp/"
	egovLawURLPrefix  = "https://laws.e-gov.go.jp/law/"
	ambiguousHint     = "法令を一意に定められませんでした。candidates から law_id を選び、law に指定して呼び直してください。"
)

// handlers は MCP ツールの入力を usecase に渡し、結果をツールの出力に変換する。
type handlers struct {
	service LawService
}

func attribution(lawID string, fetchedAt time.Time) *Attribution {
	u := egovTopURL
	if lawID != "" {
		u = egovLawURLPrefix + lawID
	}
	if fetchedAt.IsZero() {
		fetchedAt = time.Now()
	}

	return &Attribution{
		Source:      attributionSource,
		URL:         u,
		RetrievedAt: fetchedAt.Format(time.RFC3339),
		Notice:      attributionNotice,
	}
}

func toLaw(l *domain.Law, asof string) *Law {
	if l == nil {
		return nil
	}

	return &Law{
		LawID:          l.ID,
		LawNum:         l.Num,
		Title:          l.Title,
		LawType:        l.Type,
		LawRevisionID:  l.RevisionID,
		Asof:           asof,
		RevisionStatus: l.RevisionStatus,
		RepealStatus:   l.RepealStatus,
	}
}

func (h *handlers) searchLaws(ctx context.Context, in *SearchLawsInput) (*SearchLawsOutput, error) {
	res, err := h.service.SearchLaws(ctx, &domain.SearchLawsQuery{
		Title:           in.Title,
		LawNum:          in.LawNum,
		LawTypes:        in.LawType,
		IncludeRepealed: in.IncludeRepealed,
		Asof:            in.Asof,
		Limit:           in.Limit,
		Offset:          in.Offset,
	})
	if err != nil {
		return nil, err
	}

	out := &SearchLawsOutput{
		Laws:        make([]*LawSummary, 0, len(res.Laws)),
		TotalCount:  res.TotalCount,
		NextOffset:  res.NextOffset,
		Attribution: attribution("", res.FetchedAt),
	}
	for _, l := range res.Laws {
		out.Laws = append(out.Laws, &LawSummary{
			Law:              *toLaw(&l.Law, in.Asof),
			TitleKana:        l.TitleKana,
			PromulgationDate: l.PromulgationDate,
		})
	}

	return out, nil
}

func (h *handlers) searchLawText(ctx context.Context, in *SearchLawTextInput) (*SearchLawTextOutput, error) {
	res, err := h.service.SearchLawText(ctx, &domain.SearchTextQuery{
		Keyword:  in.Keyword,
		LawTypes: in.LawType,
		Asof:     in.Asof,
		Limit:    in.Limit,
		Offset:   in.Offset,
	})
	if err != nil {
		return nil, err
	}

	out := &SearchLawTextOutput{
		Hits:        make([]*LawTextHit, 0, len(res.Hits)),
		TotalCount:  res.TotalCount,
		NextOffset:  res.NextOffset,
		Attribution: attribution("", res.FetchedAt),
	}
	for _, hit := range res.Hits {
		out.Hits = append(out.Hits, &LawTextHit{
			Law:      toLaw(hit.Law, in.Asof),
			Position: hit.Position,
			Excerpt:  hit.Excerpt,
		})
	}

	return out, nil
}

func (h *handlers) getLawTOC(ctx context.Context, in *GetLawTOCInput) (*GetLawTOCOutput, error) {
	res, err := h.service.GetLawTOC(ctx, &usecase.TOCParams{
		Law:                    in.Law,
		Asof:                   in.Asof,
		IncludeSupplProvisions: in.IncludeSupplProvisions,
		IncludeAppendices:      in.IncludeAppendices,
	})
	if err != nil {
		return nil, err
	}

	return &GetLawTOCOutput{
		Law:         toLaw(res.Law, res.Asof),
		TOC:         res.TOC,
		Attribution: attribution(res.Law.ID, res.FetchedAt),
	}, nil
}

func (h *handlers) getLawText(ctx context.Context, in *GetLawTextInput) (*GetLawTextOutput, error) {
	params := &usecase.TextParams{
		Law:                            in.Law,
		Elm:                            in.Elm,
		Asof:                           in.Asof,
		IncludeAmendmentSupplProvision: in.IncludeAmendmentSupplProvision,
	}
	if in.Cursor != "" {
		c, err := decodeCursor(in.Cursor)
		if err != nil {
			return nil, err
		}
		if c.Limit != h.service.MaxChars() || c.FormatVersion != lawdoc.FormatVersion {
			return nil, fmt.Errorf("%w: the page size or text format has changed since the cursor was issued. Call get_law_text again without cursor", ErrInvalidCursor)
		}
		params = &usecase.TextParams{
			Law:                            c.Law,
			Elm:                            c.Elm,
			Asof:                           c.Asof,
			FetchAsof:                      c.FetchAsof,
			PinRevisionID:                  c.LawRevisionID,
			IncludeAmendmentSupplProvision: c.IncludeSuppl,
			Part:                           c.Part,
		}
	}
	if params.Law == "" {
		return nil, errors.New("law or cursor is required")
	}

	res, err := h.service.GetLawText(ctx, params)
	if errors.Is(err, usecase.ErrPartOutOfRange) {
		return nil, ErrInvalidCursor
	}
	if err != nil {
		return nil, err
	}
	page, hint := h.page(res, params.Law, params.IncludeAmendmentSupplProvision)

	return &GetLawTextOutput{
		Law:         toLaw(res.Law, res.Asof),
		Elm:         res.Elm,
		Text:        res.Text,
		Page:        page,
		Hint:        hint,
		Attribution: attribution(res.Law.ID, res.FetchedAt),
	}, nil
}

// page は分割の位置と、続きがあれば続きの cursor と案内を作る。
func (h *handlers) page(res *usecase.TextResult, law string, includeSuppl bool) (*Page, string) {
	page := &Page{Part: res.Part + 1, TotalParts: res.TotalParts}
	if !res.HasNext() {
		return page, ""
	}

	page.NextCursor = encodeCursor(&cursor{
		Law:           law,
		Asof:          res.Asof,
		FetchAsof:     res.FetchAsof,
		LawRevisionID: res.Law.RevisionID,
		Elm:           res.Elm,
		IncludeSuppl:  includeSuppl,
		Limit:         h.service.MaxChars(),
		FormatVersion: lawdoc.FormatVersion,
		Part:          res.Part + 1,
	})
	hint := fmt.Sprintf(
		"本文が長いため %d 分割しています。これは %d 番目です。続きは get_law_text に cursor として page.next_cursor を渡して取得してください。get_law_toc で目次を見て elm で範囲を絞ることもできます。",
		res.TotalParts, res.Part+1,
	)

	return page, hint
}

func (h *handlers) getArticle(ctx context.Context, in *GetArticleInput) (*GetArticleOutput, error) {
	res, err := h.service.GetArticle(ctx, &usecase.ArticleParams{
		Law:       in.Law,
		Article:   in.Article,
		Paragraph: in.Paragraph,
		Item:      in.Item,
		ItemNum:   in.ItemNum,
		Asof:      in.Asof,
	})
	if err != nil {
		return nil, err
	}

	lawID := ""
	if res.Law != nil {
		lawID = res.Law.ID
	}
	out := &GetArticleOutput{
		Status:      string(res.Status),
		Law:         toLaw(res.Law, res.Asof),
		Elm:         res.Elm,
		Attribution: attribution(lawID, res.FetchedAt),
	}
	if res.Heading != nil {
		out.Article = &ArticleHeading{Title: res.Heading.Title, Caption: res.Heading.Caption}
	}
	if res.Text != nil {
		out.Text = res.Text.Text
		// 続きは get_law_text で取得するので、本文の取得に使った法令の指定 (題名なら解決した law_id) を cursor に入れる。
		// 最初の取得と同じ指定にして、続きをキャッシュに当てる。
		out.Page, out.Hint = h.page(res.Text, res.LawRef, false)
	}
	if res.Status == usecase.ArticleAmbiguous {
		out.Hint = ambiguousHint
		out.Candidates = make([]*Law, 0, len(res.Candidates))
		for _, l := range res.Candidates {
			out.Candidates = append(out.Candidates, toLaw(l, in.Asof))
		}
	}

	return out, nil
}

func (h *handlers) listRevisions(ctx context.Context, in *ListRevisionsInput) (*ListRevisionsOutput, error) {
	res, total, err := h.service.ListRevisions(ctx, in.Law, in.Limit)
	if err != nil {
		return nil, err
	}

	out := &ListRevisionsOutput{
		Law:         toLaw(res.Law, ""),
		Revisions:   make([]*Revision, 0, len(res.Revisions)),
		TotalCount:  total,
		Attribution: attribution(res.Law.ID, res.FetchedAt),
	}
	for _, r := range res.Revisions {
		out.Revisions = append(out.Revisions, &Revision{
			LawRevisionID:            r.RevisionID,
			AmendmentEnforcementDate: r.EnforcementDate,
			AmendmentLawTitle:        r.AmendmentLawTitle,
			AmendmentLawNum:          r.AmendmentLawNum,
			IsCurrent:                r.IsCurrent(),
			Status:                   r.Status,
		})
	}

	return out, nil
}
