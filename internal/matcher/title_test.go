package matcher

import "testing"

func TestDistinctCandidates(t *testing.T) {
	var ranking Ranking
	ranking.Consider(1, 0.98)
	ranking.Consider(1, 1)
	ranking.Consider(0, 1)
	if !ranking.Unique() || ranking.ID != 1 {
		t.Fatal(ranking)
	}
	ranking.Consider(2, 0.98)
	if ranking.Unique() {
		t.Fatal("ambiguous title")
	}
	if Similarity(Normalize("學生會也有洞！"), Normalize("学生会也有洞")) != 1 {
		t.Fatal("traditional title mismatch")
	}
}
