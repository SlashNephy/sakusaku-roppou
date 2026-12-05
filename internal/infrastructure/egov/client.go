package egov

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// Client は e-Gov 法令 API の応答を型に読み込んで返す。
type Client struct {
	fetcher Fetcher
}

// NewClient は Client を作る。
func NewClient(fetcher Fetcher) *Client {
	return &Client{fetcher: fetcher}
}

// LawsParams は /laws の検索条件である。
type LawsParams struct {
	LawID        string
	LawTitle     string
	LawNum       string
	LawTypes     []string
	RepealStatus []string
	Asof         string
	Limit        int
	Offset       int
}

// Laws は法令一覧を検索する。
func (c *Client) Laws(ctx context.Context, p *LawsParams) (*LawsResponse, error) {
	q := url.Values{}
	setIfNotEmpty(q, "law_id", p.LawID)
	setIfNotEmpty(q, "law_title", p.LawTitle)
	setIfNotEmpty(q, "law_num", p.LawNum)
	setIfNotEmpty(q, "law_type", strings.Join(p.LawTypes, ","))
	setIfNotEmpty(q, "repeal_status", strings.Join(p.RepealStatus, ","))
	setIfNotEmpty(q, "asof", p.Asof)
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}
	// 現行の法令履歴は使わないので、応答を小さくするために省く。
	q.Set("omit_current_revision_info", "true")

	resp := new(LawsResponse)
	if err := c.get(ctx, &Request{Endpoint: EndpointLaws, Query: q}, resp); err != nil {
		return nil, err
	}

	return resp, nil
}

// KeywordParams は /keyword の検索条件である。
type KeywordParams struct {
	Keyword  string
	LawTypes []string
	Asof     string
	Limit    int
	Offset   int
}

// HighlightTag は /keyword が一致箇所を囲むタグである。
const HighlightTag = "span"

// Keyword は法令本文を全文検索する。
func (c *Client) Keyword(ctx context.Context, p *KeywordParams) (*KeywordResponse, error) {
	q := url.Values{}
	q.Set("keyword", p.Keyword)
	setIfNotEmpty(q, "law_type", strings.Join(p.LawTypes, ","))
	setIfNotEmpty(q, "asof", p.Asof)
	q.Set("highlight_tag", HighlightTag)
	if p.Limit > 0 {
		q.Set("limit", strconv.Itoa(p.Limit))
	}
	if p.Offset > 0 {
		q.Set("offset", strconv.Itoa(p.Offset))
	}

	resp := new(KeywordResponse)
	if err := c.get(ctx, &Request{Endpoint: EndpointKeyword, Query: q}, resp); err != nil {
		return nil, err
	}

	return resp, nil
}

// LawDataParams は /law_data の取得条件である。
type LawDataParams struct {
	// LawIDOrNumOrRevisionID は law_id、法令番号、law_revision_id のいずれかである。
	LawIDOrNumOrRevisionID      string
	Elm                         string
	Asof                        string
	OmitAmendmentSupplProvision bool
}

// LawData は法令本文を取得する。
func (c *Client) LawData(ctx context.Context, p *LawDataParams) (*LawDataResponse, error) {
	q := url.Values{}
	setIfNotEmpty(q, "elm", p.Elm)
	setIfNotEmpty(q, "asof", p.Asof)
	q.Set("json_format", "full")
	q.Set("law_full_text_format", "json")
	if p.OmitAmendmentSupplProvision {
		q.Set("omit_amendment_suppl_provision", "true")
	}

	resp := new(LawDataResponse)
	req := &Request{Endpoint: EndpointLawData, PathParam: p.LawIDOrNumOrRevisionID, Query: q}
	if err := c.get(ctx, req, resp); err != nil {
		return nil, err
	}

	return resp, nil
}

// LawRevisions は法令の改正履歴を取得する。
func (c *Client) LawRevisions(ctx context.Context, lawIDOrNum string) (*LawRevisionsResponse, error) {
	resp := new(LawRevisionsResponse)
	req := &Request{Endpoint: EndpointLawRevisions, PathParam: lawIDOrNum, Query: url.Values{}}
	if err := c.get(ctx, req, resp); err != nil {
		return nil, err
	}

	return resp, nil
}

func (c *Client) get(ctx context.Context, req *Request, out fetchedAtSetter) error {
	resp, err := c.fetcher.Fetch(ctx, req)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.Body, out); err != nil {
		return fmt.Errorf("failed to decode e-Gov API response of %s: %w", req.Endpoint, err)
	}
	out.setFetchedAt(resp.FetchedAt)

	return nil
}

func setIfNotEmpty(q url.Values, key, value string) {
	if value != "" {
		q.Set(key, value)
	}
}
