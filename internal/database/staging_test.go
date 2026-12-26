package database

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
)

func TestRecoveryOnlyForLegacyTempDenial(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	}()
	const old = `mkdir \\?\C:\Users\Example\AppData\Local\Temp\MediaFlow-2039433957: Access is denied.`
	cases := []struct {
		msg           string
		title, target any
		want          Status
	}{
		{old, nil, nil, Detected},
		{old, "Existing", nil, Failed},
		{old, nil, "target.mkv", Failed},
		{`mkdir \\?\D:\Media\MediaFlow-2039433957: Access is denied.`, nil, nil, Failed},
		{`mkdir \\?\C:\Users\Example\AppData\Local\Temp\MediaFlow-1\other: Access is denied.`, nil, nil, Failed},
		{"all staging candidates failed: " + old, nil, nil, Failed},
		{"other failure", nil, nil, Failed},
	}
	for i, c := range cases {
		if _, err := db.Discover(ctx, []Source{{Path: filepath.Join(dir, fmt.Sprintf("Film%d.mkv", i)), Size: 10}}); err != nil {
			t.Fatal(err)
		}
		if _, err := db.db.ExecContext(ctx, "UPDATE media_records SET status=?,error_msg=?,title=?,target_path=? WHERE id=?", Failed, c.msg, c.title, c.target, i+1); err != nil {
			t.Fatal(err)
		}
	}
	for range 2 {
		if err := db.RecoverQueue(ctx); err != nil {
			t.Fatal(err)
		}
		for i, c := range cases {
			r, err := db.Record(ctx, int64(i+1))
			if err != nil || r.Status != c.want || r.Status == Detected && r.Error != "" || r.Status == Failed && r.Error != c.msg {
				t.Fatal(i, r, err)
			}
		}
	}
}
