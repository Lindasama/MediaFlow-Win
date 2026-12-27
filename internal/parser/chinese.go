package parser

import (
	_ "embed"
	"strings"
	"unicode"
)

//go:embed unihan.txt
var unihan string

var simplified = func() map[rune]rune {
	_, data, ok := strings.Cut(unihan, "[Pairs]")
	if !ok {
		panic("missing embedded Unihan mappings")
	}
	table := make(map[rune]rune)
	for _, row := range strings.Fields(data) {
		pairs := []rune(row)
		if len(pairs)%2 != 0 {
			panic("invalid embedded Unihan pair")
		}
		for i := 0; i < len(pairs); i += 2 {
			table[pairs[i]] = pairs[i+1]
		}
	}
	return table
}()

// SimplifiedTitle is for search and comparison only. Preserve Japanese
// titles containing kana, and leave ambiguous Chinese mappings untouched.
func SimplifiedTitle(title string) string {
	for _, r := range title {
		if unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) {
			return title
		}
	}
	return strings.Map(func(r rune) rune {
		if s, ok := simplified[r]; ok {
			return s
		}
		return r
	}, title)
}
