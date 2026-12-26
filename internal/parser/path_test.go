package parser

import (
	"runtime"
	"testing"
)

func TestWindowsPaths(t *testing.T) {
	if SanitizeName("a:b?*. ") != "a：b？＊" || SanitizeName("CON.txt") == "CON.txt" {
		t.Fatal("unsafe generated name")
	}
	if runtime.GOOS != "windows" {
		return
	}
	for p, want := range map[string]string{
		`D:\视频\test.mkv`: `\\?\D:\视频\test.mkv`,
		`\\nas\media\电影`: `\\?\UNC\nas\media\电影`,
	} {
		if got, err := Native(p); err != nil || got != want {
			t.Fatal(p, got, err)
		}
		if got, err := Absolute(want); err != nil || got != p {
			t.Fatal(want, got, err)
		}
	}
	for _, path := range []string{`D:relative`, `D:\src\..\outside`, `D:\A:stream`, `\\.\pipe\device`, `\\nas`, `C:\AUX.mp4`} {
		if _, err := Native(path); err == nil {
			t.Fatal("accepted", path)
		}
	}
}
