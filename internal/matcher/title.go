// Package matcher ranks normalized titles independently of metadata providers.
package matcher

import (
	"strings"
	"unicode"

	"mediaflow/internal/parser"
)

// Normalize folds character variants, case and punctuation before ranking.
func Normalize(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, parser.SimplifiedTitle(s))
}

// Similarity compares normalized titles using the Dice coefficient of
// character pairs. Exact matches work for one-character titles too.
func Similarity(a, b string) float64 {
	if a == "" || b == "" {
		return 0
	}
	if a == b {
		return 1
	}
	x, y := []rune(a), []rune(b)
	if len(x) < 2 || len(y) < 2 {
		return 0
	}
	pairs := make(map[[2]rune]int)
	for i := 1; i < len(x); i++ {
		pairs[[2]rune{x[i-1], x[i]}]++
	}
	hits := 0
	for i := 1; i < len(y); i++ {
		pair := [2]rune{y[i-1], y[i]}
		if pairs[pair] > 0 {
			pairs[pair]--
			hits++
		}
	}
	return 2 * float64(hits) / float64(len(x)+len(y)-2)
}

const MinimumConfidence = 0.85

// Ranking tracks two distinct candidates. Multiple aliases of one ID do not
// compete with each other or hide a tie with another work.
type Ranking struct {
	ID       int
	Best     float64
	runnerUp float64
}

func (r *Ranking) Consider(id int, score float64) {
	if id <= 0 || score <= 0 {
		return
	}
	if id == r.ID {
		r.Best = max(r.Best, score)
		return
	}
	if score > r.Best {
		r.runnerUp, r.Best, r.ID = r.Best, score, id
		return
	}
	r.runnerUp = max(r.runnerUp, score)
}
func (r Ranking) Unique() bool { return r.Best >= MinimumConfidence && r.Best-r.runnerUp >= 0.05 }
