package deploy

import "testing"

func TestEmbeddedTrayIcon(t *testing.T) {
	icon, err := mediaIcon()
	if err != nil {
		t.Fatal(err)
	}
	if ok, _, err := user.NewProc("DestroyIcon").Call(icon); ok == 0 {
		t.Fatalf("DestroyIcon: %v", err)
	}
}
