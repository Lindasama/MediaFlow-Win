package server

import (
	"context"
	"encoding/json"
	"mediaflow/internal/parser"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTrayRegistrationStatus(t *testing.T) {
	a := testApp(t)
	if a.trayInfo().State != "off" {
		t.Fatal(a.trayInfo())
	}
	a.cfg.Tray = true
	if a.trayInfo().State != "starting" {
		t.Fatal(a.trayInfo())
	}
	for _, state := range []string{"ready", "retrying", "error", "service"} {
		a.trayState.Store(&trayStatus{State: state, Message: "tray feedback"})
		for _, endpoint := range []string{"/api/admin/status", "/api/dashboard"} {
			var body struct {
				Tray trayStatus `json:"tray_status"`
			}
			if err := json.Unmarshal([]byte(request(t, a, "GET", endpoint, "", 200)), &body); err != nil || body.Tray.State != state || body.Tray.Message != "tray feedback" {
				t.Fatal(body, err)
			}
		}
	}
}

func TestDashboardMaintenancePrivacy(t *testing.T) {
	a := testApp(t)
	const secret = "unique-test-cookie-0123456789"
	if !a.auth.begin("10.1.2.3") {
		t.Fatal("login")
	}
	a.auth.finish("10.1.2.3", secret)
	status := request(t, a, "GET", "/api/admin/status", "", 200)
	var v struct{ Sessions []device }
	if err := json.Unmarshal([]byte(status), &v); err != nil || len(v.Sessions) != 1 || strings.Contains(status, secret) {
		t.Fatal(err, status)
	}
	request(t, a, "POST", "/api/admin/revoke", `{"id":"`+v.Sessions[0].ID+`"}`, 200)
	if len(a.auth.sessions) != 0 || len(a.auth.peers) != 0 {
		t.Fatal("session retained")
	}
	a.cfg.QBPassword = secret
	raw := request(t, a, "GET", "/api/admin/diagnostics", "", 200)
	for _, s := range []string{secret, a.cfg.Token, filepath.Base(a.dir), "10.1.2.3"} {
		if strings.Contains(raw, s) {
			t.Fatal(raw)
		}
	}
	request(t, a, "POST", "/api/admin/install", `{"version":"3.0.0","confirm":false}`, 400)
	request(t, a, "POST", "/api/admin/install", `{"version":"3.0.0","confirm":true}`, 409)
}
func TestRuleDryRun(t *testing.T) {
	a := testApp(t)
	raw := request(t, a, "POST", "/api/rules/test", `{"name":"Summer.OVA.mkv","rules":[{"name":"ova","enabled":true,"pattern":"ova","action":"review"}]}`, 200)
	if !strings.Contains(raw, "review") {
		t.Fatal(raw)
	}
	request(t, a, "POST", "/api/rules/test", `{"name":"Anime","rules":[{"name":"bad","enabled":true,"pattern":"[","action":"review"}]}`, 400)
}
func TestPruneScheduledOnly(t *testing.T) {
	a := testApp(t)
	ctx := context.Background()
	folder, err := backupFolder(a.dir, a.cfg, true)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	names := []string{"auto-20240101-120000-0000000000000000.mfb", "auto-20240101-120100-0000000000000000.mfb", "20240101-120200-0000000000000000.mfb", "auto-important.mfb", "auto-20240101-120300-0000000000000000.mfb"}
	for i, n := range names {
		p, err := parser.AppFile(filepath.Join(folder, n))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(p, []byte(n), 0600); err != nil {
			t.Fatal(err)
		}
		stamp := now.Add(time.Duration(i-5) * time.Hour)
		if err = os.Chtimes(p, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	a.cfg.BackupKeep = 2
	if err = a.pruneAutomatic(ctx, backupInfo{At: now, ID: names[4]}); err != nil {
		t.Fatal(err)
	}
	for i, n := range names {
		p, err := parser.AppFile(filepath.Join(folder, n))
		if err != nil {
			t.Fatal(err)
		}
		_, err = os.Stat(p)
		if i == 0 && !os.IsNotExist(err) || i > 0 && err != nil {
			t.Fatal(i, err)
		}
	}
}
