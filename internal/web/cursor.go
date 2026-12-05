package web

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
)

// cursorVersion は cursor の形式の版である。形式を変えたら上げる。
const cursorVersion = 2

// ErrInvalidCursor は cursor が読めないことを示す。
var ErrInvalidCursor = errors.New("invalid cursor")

// cursor は本文の続きを指す。サーバーは状態を持たないので、続きの特定に要る値をすべて入れる。
// 続きは、最初の取得と同じ法令の指定と時点で取得してキャッシュに当てる。法令履歴 ID で版を固定するので、
// 途中で法令が改正されても、同じ版の続きが返る。
type cursor struct {
	Version int `json:"v"`
	// Law と Asof は、利用者が指定した法令と時点である。
	Law  string `json:"q"`
	Asof string `json:"a,omitempty"`
	// FetchAsof は、最初の取得でデータ源に渡した時点である。
	FetchAsof     string `json:"d,omitempty"`
	LawRevisionID string `json:"r"`
	Elm           string `json:"e,omitempty"`
	IncludeSuppl  bool   `json:"s,omitempty"`
	// Limit と FormatVersion は、分割に使った文字数の上限と整形の規則の版である。
	// どちらかが違えば分割の位置がずれるので、一致しない cursor は受け付けない。
	Limit         int `json:"l"`
	FormatVersion int `json:"f"`
	// Part は 0 から数えた部分の番号である。
	Part int `json:"p"`
}

func encodeCursor(c *cursor) string {
	c.Version = cursorVersion
	data, err := json.Marshal(c)
	if err != nil {
		// 文字列と数値だけの構造体なので、失敗しない。
		panic(fmt.Sprintf("failed to encode cursor: %v", err))
	}

	return base64.RawURLEncoding.EncodeToString(data)
}

func decodeCursor(s string) (*cursor, error) {
	data, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, ErrInvalidCursor
	}
	c := new(cursor)
	if err := json.Unmarshal(data, c); err != nil {
		return nil, ErrInvalidCursor
	}
	if c.Version != cursorVersion || c.Law == "" || c.LawRevisionID == "" || c.Part < 0 || c.Limit <= 0 {
		return nil, ErrInvalidCursor
	}

	return c, nil
}
