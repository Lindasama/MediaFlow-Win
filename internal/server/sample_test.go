package server

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestLocalChapterSample(t *testing.T) {
	root := os.Getenv("MEDIAFLOW_SAMPLE_DIR")
	if root == "" {
		t.Skip("optional read-only chapter preview")
	}
	a := testApp(t)
	a.cfg.SourcePaths = []string{root}
	p, err := a.plan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, item := range p.Items {
		if item.Reason == "" {
			if !strings.Contains(item.Match, fmt.Sprintf("REBEL3199 · S01E%d", 23+n)) {
				t.Error(item.Match)
			}
			t.Log(item.Match)
			n++
		}
	}
	t.Logf("%d videos, %d candidates, %d excluded", len(p.Items), n, len(p.Items)-n)
	if len(p.Items) != 11 || n != 4 {
		t.Fatal("unexpected plan")
	}
}
