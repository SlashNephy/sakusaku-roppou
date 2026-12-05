package egov

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/SlashNephy/sakusaku-roppou/internal/domain"
)

// Repository は e-Gov 法令 API を使う domain.LawRepository である。
// e-Gov の応答の型を domain のモデルに、e-Gov のエラーコードを domain のエラーに変換する。
type Repository struct {
	client *Client
}

var _ domain.LawRepository = new(Repository)

// NewRepository は Repository を作る。
func NewRepository(client *Client) *Repository {
	return &Repository{client: client}
}

var highlightPattern = regexp.MustCompile(`<` + HighlightTag + `>(.*?)</` + HighlightTag + `>`)

// SearchLaws は /laws で法令を探す。
func (r *Repository) SearchLaws(ctx context.Context, q *domain.SearchLawsQuery) (*domain.SearchLawsResult, error) {
	p := &LawsParams{
		LawID:    q.LawID,
		LawTitle: q.Title,
		LawNum:   q.LawNum,
		LawTypes: q.LawTypes,
		Asof:     q.Asof,
		Limit:    q.Limit,
		Offset:   q.Offset,
	}
	if !q.IncludeRepealed {
		p.RepealStatus = []string{"None"}
	}
	resp, err := r.client.Laws(ctx, p)
	if IsNoResults(err) {
		return &domain.SearchLawsResult{Laws: []*domain.LawSummary{}}, nil
	}
	if err != nil {
		return nil, toDomainError(err)
	}

	out := &domain.SearchLawsResult{
		FetchedAt:  resp.FetchedAt,
		Laws:       make([]*domain.LawSummary, 0, len(resp.Laws)),
		TotalCount: resp.TotalCount,
		NextOffset: nextOffset(resp.NextOffset),
	}
	for _, item := range resp.Laws {
		summary := &domain.LawSummary{Law: *toLaw(item.LawInfo, item.RevisionInfo)}
		if item.LawInfo != nil {
			summary.PromulgationDate = item.LawInfo.PromulgationDate
		}
		if item.RevisionInfo != nil {
			summary.TitleKana = item.RevisionInfo.LawTitleKana
		}
		out.Laws = append(out.Laws, summary)
	}

	return out, nil
}

// SearchText は /keyword で本文を全文検索する。一致した語は Markdown の太字にする。
func (r *Repository) SearchText(ctx context.Context, q *domain.SearchTextQuery) (*domain.SearchTextResult, error) {
	resp, err := r.client.Keyword(ctx, &KeywordParams{
		Keyword:  q.Keyword,
		LawTypes: q.LawTypes,
		Asof:     q.Asof,
		Limit:    q.Limit,
		Offset:   q.Offset,
	})
	if IsNoResults(err) {
		return &domain.SearchTextResult{Hits: []*domain.TextHit{}}, nil
	}
	if err != nil {
		return nil, toDomainError(err)
	}

	out := &domain.SearchTextResult{
		FetchedAt:  resp.FetchedAt,
		Hits:       []*domain.TextHit{},
		TotalCount: resp.TotalCount,
		NextOffset: nextOffset(resp.NextOffset),
	}
	for _, item := range resp.Items {
		law := toLaw(item.LawInfo, item.RevisionInfo)
		for _, sentence := range item.Sentences {
			out.Hits = append(out.Hits, &domain.TextHit{
				Law:      law,
				Position: sentence.Position,
				Excerpt:  highlightPattern.ReplaceAllString(sentence.Text, "**$1**"),
			})
		}
	}

	return out, nil
}

// GetDocument は /law_data で本文を取得する。
func (r *Repository) GetDocument(ctx context.Context, q *domain.DocumentQuery) (*domain.Document, error) {
	resp, err := r.client.LawData(ctx, &LawDataParams{
		LawIDOrNumOrRevisionID:      q.Law,
		Elm:                         q.Elm,
		Asof:                        q.Asof,
		OmitAmendmentSupplProvision: q.OmitAmendmentSupplProvision,
	})
	if err != nil {
		return nil, toDomainError(err)
	}
	if resp.LawFullText == nil || resp.LawFullText.Root == nil {
		return nil, errors.New("e-Gov API returned no law text")
	}

	return &domain.Document{
		FetchedAt: resp.FetchedAt,
		Law:       toLaw(resp.LawInfo, resp.RevisionInfo),
		Root:      resp.LawFullText.Root,
	}, nil
}

// ListRevisions は /law_revisions で改正履歴を取得する。Law には現在施行されている版を入れる。
func (r *Repository) ListRevisions(ctx context.Context, law string) (*domain.RevisionsResult, error) {
	resp, err := r.client.LawRevisions(ctx, law)
	if err != nil {
		return nil, toDomainError(err)
	}

	out := &domain.RevisionsResult{
		FetchedAt: resp.FetchedAt,
		Revisions: make([]*domain.Revision, 0, len(resp.Revisions)),
	}
	var current *RevisionInfo
	for _, rev := range resp.Revisions {
		if current == nil && rev.CurrentRevisionStatus == domain.RevisionStatusCurrent {
			current = rev
		}
		out.Revisions = append(out.Revisions, &domain.Revision{
			RevisionID:        rev.LawRevisionID,
			EnforcementDate:   rev.AmendmentEnforcementDate,
			AmendmentLawTitle: rev.AmendmentLawTitle,
			AmendmentLawNum:   rev.AmendmentLawNum,
			Status:            rev.CurrentRevisionStatus,
		})
	}
	if current == nil && len(resp.Revisions) > 0 {
		current = resp.Revisions[0]
	}
	out.Law = toLaw(resp.LawInfo, current)

	return out, nil
}

func toLaw(info *LawInfo, rev *RevisionInfo) *domain.Law {
	l := new(domain.Law)
	if info != nil {
		l.ID = info.LawID
		l.Num = info.LawNum
		l.Type = info.LawType
	}
	if rev != nil {
		l.Title = rev.LawTitle
		l.RevisionID = rev.LawRevisionID
		l.RevisionStatus = rev.CurrentRevisionStatus
		l.RepealStatus = rev.RepealStatus
		if l.Type == "" {
			l.Type = rev.LawType
		}
	}

	return l
}

func nextOffset(p *int) int {
	if p == nil {
		return 0
	}

	return *p
}

// toDomainError は e-Gov のエラーを domain のエラーに変換する。メッセージには e-Gov のエラーコードを残す。
func toDomainError(err error) error {
	apiErr, ok := errors.AsType[*APIError](err)
	switch {
	case !ok:
		return fmt.Errorf("%w: %w", domain.ErrUnavailable, err)
	case apiErr.Code == CodeElementNotFound:
		return fmt.Errorf("%w (e-Gov code %s)", domain.ErrElementNotFound, apiErr.Code)
	case apiErr.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%w (e-Gov code %s: %s). law must be a law_id, law number or law_revision_id; use search_laws to find the law_id from a title",
			domain.ErrLawNotFound, apiErr.Code, apiErr.Message)
	case apiErr.IsClientError():
		return fmt.Errorf("e-Gov rejected the request (code %s): %s", apiErr.Code, apiErr.Message)
	default:
		return fmt.Errorf("%w: e-Gov API failed (status %d). Try again later", domain.ErrUnavailable, apiErr.StatusCode)
	}
}
