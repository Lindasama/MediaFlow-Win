package parser

import "testing"

func TestUncertainEpisodeGroups(t *testing.T) {
	for name, want := range map[string]string{"Show - 01+02 [1080p]": "合并集", "Show [12.5]": "小数集", "某动画 总集篇": "总集篇", "示例 前編": "分篇", "新番 先行配信": "先行放送", "Show S01E02 [1080p]": ""} {
		if got := SpecialCase(name); got != want {
			t.Fatal(name, got)
		}
	}
}
