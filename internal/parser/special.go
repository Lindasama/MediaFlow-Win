package parser

import "regexp"

var specialCases = []struct {
	label string
	re    *regexp.Regexp
}{
	{"合并集", regexp.MustCompile(`(?i)(?:\bS\d{1,3}E|\bEp?|第|\[| - )\s*\d{1,4}\s*(?:[-~+&至]|\]\[|集至)\s*(?:S\d+E|Ep?|第)?\d{1,4}(?:$|[\]集話话 ._-])`)},
	{"小数集", regexp.MustCompile(`(?i)(?:\bS\d+E|\bEp?|第|\[| - )\s*\d{1,4}\.\d{1,2}(?:$|[\]集話话 ._-])`)},
	{"总集篇", regexp.MustCompile(`(?i)(?:总集篇|總集篇|回顾篇|回顧篇|\brecap\b)`)},
	{"先行放送", regexp.MustCompile(`(?:先行放送|先行上映|先行配信|先行版)`)},
	{"分篇", regexp.MustCompile(`(?:上篇|下篇|前篇|後篇|后篇|前編|後編|上編|下編)(?:$|[ \]】.])`)},
}

func SpecialCase(stem string) string {
	for _, c := range specialCases {
		if c.re.MatchString(stem) {
			return c.label
		}
	}
	return ""
}
