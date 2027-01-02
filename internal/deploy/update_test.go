package deploy

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
)

func TestStableUpdatesOnly(t *testing.T) {
	for tag, want := range map[string]bool{"v10.0.1": true, "v1.8.6": true, "v1.8.5": false, "v1.8.4": false, "v1.8.3": false, "v1.8.2": false, "v1.8.1": false, "v1.8.0": false, "v1.7.1": false, "v1.7.0": false, "v1.6.99": false, "v1.6.4": false, "v2.0.0": true} {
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
func TestRinSortRelease(t *testing.T) {
	const asset = "RinSort-v10.0.1-windows-amd64.zip"
	digest := "sha256:" + strings.Repeat("a", 64)
	data := fmt.Sprintf(`{"tag_name":"v10.0.1","assets":[{"name":"%s","digest":"%s"}]}`, asset, digest)
	got, err := parseRelease([]byte(data))
	if err != nil || !got.Newer || got.digest != digest || got.url != "https://github.com/Lindasama/RinSort/releases/download/v10.0.1/"+asset {
		t.Fatal(got, err)
	}
	for _, invalid := range []string{strings.Replace(data, digest, "", 1), strings.Replace(data, "RinSort-", "Other-", 1)} {
		if _, err := parseRelease([]byte(invalid)); err == nil {
			t.Fatal("accepted invalid release", invalid)
		}
	}
	for _, name := range []string{"", "other.exe", "../RinSort.exe", "dir\\MediaFlow.exe"} {
		if validProgram(name) {
			t.Fatalf("accepted unsafe update target %q", name)
		}
	}
}

func TestRejectInvalidUpdate(t *testing.T) {
	for _, name := range []string{"../RinSort.exe", "RinSort.exe", "MediaFlow.exe"} {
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
