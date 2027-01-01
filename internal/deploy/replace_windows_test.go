package deploy

import (
	"crypto/sha256"
	"errors"
	"mediaflow/internal/parser"
	"path/filepath"
	"testing"
)

func TestUpgradeRollsBackOnStartupFailure(t *testing.T) {
	for _, name := range []string{program, legacyProgram} {
		t.Run(name, func(t *testing.T) { testReplace(t, name) })
	}
}

func testReplace(t *testing.T, name string) {
	for _, fail := range []bool{true, false} {
		dir := t.TempDir()
		stage, err := parser.StateDir(dir, "updates", "test")
		if err != nil {
			t.Fatal(err)
		}
		p := Package{path: filepath.Join(stage, "next.exe"), name: name, hash: sha256.Sum256([]byte("next"))}
		live := filepath.Join(dir, name)
		if err = parser.StateWrite(live, []byte("old")); err != nil {
			t.Fatal(err)
		}
		if err = parser.StateWrite(p.path, []byte("next")); err != nil {
			t.Fatal(err)
		}
		failure := errors.New("new image failed")
		launches := 0
		err = p.replace(dir, func(path string, watch bool) error {
			launches++
			data, e := parser.StateRead(path, 64)
			if e != nil || watch && string(data) != "next" || !watch && string(data) != "old" {
				t.Fatal(e)
			}
			if fail && watch {
				return failure
			}
			return nil
		})
		data, e := parser.StateRead(live, 64)
		if e != nil || fail && (!errors.Is(err, failure) || string(data) != "old" || launches != 2) || !fail && (err != nil || string(data) != "next" || launches != 1) {
			t.Fatal(err, e, launches, string(data))
		}
	}
}
