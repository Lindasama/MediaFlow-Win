package deploy

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestStableUpdatesOnly(t *testing.T) {
	for tag, want := range map[string]bool{"v10.0.1": true, "v1.8.2": true, "v1.8.1": false, "v1.8.0": false, "v1.7.1": false, "v1.7.0": false, "v1.6.99": false, "v1.6.4": false, "v2.0.0": true} {
		if got, err := newer(tag); err != nil || got != want {
			t.Fatal(tag, got, err)
		}
	}
	for _, tag := range []string{"v1.8.1-beta", "../v9.9.9", "v1.7.2.0", "v01.7.3"} {
		if _, err := newer(tag); err == nil {
			t.Fatal(tag)
		}
	}
}
func TestRejectInvalidUpdate(t *testing.T) {
	for _, name := range []string{"../MediaFlow.exe", "MediaFlow.exe"} {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		f, e := z.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.Write([]byte("invalid")); e != nil {
			t.Fatal(e)
		}
		if e = z.Close(); e != nil {
			t.Fatal(e)
		}
		for _, d := range []string{"", fmt.Sprintf("sha256:%x", sha256.Sum256(buf.Bytes()))} {
			if _, e = extract(buf.Bytes(), d); e == nil {
				t.Fatal(name, d)
			}
		}
	}
}
