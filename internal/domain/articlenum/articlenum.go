// Package articlenum は条番号の表記を e-Gov の Num 属性の形 (例: 398_2) に正規化する。
package articlenum

import (
	"errors"
	"strconv"
	"strings"
	"unicode"
)

// ErrInvalid は条番号として読めない入力であることを示す。
var ErrInvalid = errors.New("invalid article number")

// Normalize は「709」「709条」「第七百九条」「398条の2」「398の2」「398-2」などを、
// 半角数字を _ でつないだ形 (例: 709、398_2) に正規化する。
func Normalize(s string) (string, error) {
	s = strings.TrimSpace(toHalfWidth(s))
	s = strings.TrimPrefix(s, "第")
	s = strings.ReplaceAll(s, "条", "")
	s = strings.ReplaceAll(s, " ", "")

	// 枝番号の区切りは「の」「-」「_」のいずれも受け付ける。
	replacer := strings.NewReplacer("の", "_", "-", "_", "ー", "_", "−", "_")
	s = replacer.Replace(s)

	parts := strings.Split(s, "_")
	nums := make([]string, 0, len(parts))
	for _, p := range parts {
		n, err := parseNumber(p)
		if err != nil {
			return "", err
		}
		nums = append(nums, strconv.Itoa(n))
	}

	return strings.Join(nums, "_"), nil
}

// NormalizeItem は「8の2」「八号の二」「第8号の2」などの号番号を、半角数字を _ でつないだ形 (例: 8_2) に正規化する。
func NormalizeItem(s string) (string, error) {
	return Normalize(strings.ReplaceAll(s, "号", ""))
}

// parseNumber は算用数字か漢数字を数値にする。
func parseNumber(s string) (int, error) {
	if s == "" {
		return 0, ErrInvalid
	}
	if n, err := strconv.Atoi(s); err == nil {
		if n <= 0 {
			return 0, ErrInvalid
		}

		return n, nil
	}

	return parseKanji(s)
}

// kanjiDigit は漢数字の 1 桁を数値にする。漢数字の 1 桁でなければ ok を false にする。
func kanjiDigit(r rune) (int, bool) {
	if r == '零' {
		return 0, true
	}
	if i := strings.IndexRune("〇一二三四五六七八九", r); i >= 0 {
		// 漢数字は UTF-8 で 3 バイトである。
		return i / len("〇"), true
	}

	return 0, false
}

// kanjiUnit は位取りの漢字 (十、百、千) を数値にする。
func kanjiUnit(r rune) (int, bool) {
	switch r {
	case '十':
		return 10, true
	case '百':
		return 100, true
	case '千':
		return 1000, true
	}

	return 0, false
}

// parseKanji は「七百九」「千四十四」「二十」のような漢数字を数値にする。
// 位取りの漢字を使わない「一〇四四」の形も受け付ける。
func parseKanji(s string) (int, error) {
	hasUnit := strings.ContainsAny(s, "十百千")
	total, current := 0, 0
	for _, r := range s {
		if d, ok := kanjiDigit(r); ok {
			if hasUnit {
				current = d
			} else {
				current = current*10 + d
			}

			continue
		}
		u, ok := kanjiUnit(r)
		if !ok {
			return 0, ErrInvalid
		}
		if current == 0 {
			current = 1
		}
		total += current * u
		current = 0
	}
	total += current
	if total <= 0 {
		return 0, ErrInvalid
	}

	return total, nil
}

func toHalfWidth(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= '０' && r <= '９' {
			return r - '０' + '0'
		}
		if r == '　' || unicode.IsSpace(r) {
			return ' '
		}

		return r
	}, s)
}
