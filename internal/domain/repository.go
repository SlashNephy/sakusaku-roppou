package domain

import "context"

//go:generate go tool mockgen -source=repository.go -destination=mock/repository.go -package=mock

// LawRepository は法令のデータ源である。
// 一致するものがない検索は、エラーにせず空の結果を返す。
type LawRepository interface {
	SearchLaws(ctx context.Context, q *SearchLawsQuery) (*SearchLawsResult, error)
	SearchText(ctx context.Context, q *SearchTextQuery) (*SearchTextResult, error)
	GetDocument(ctx context.Context, q *DocumentQuery) (*Document, error)
	// ListRevisions は改正履歴を返す。law は law_id か法令番号である。
	ListRevisions(ctx context.Context, law string) (*RevisionsResult, error)
}
