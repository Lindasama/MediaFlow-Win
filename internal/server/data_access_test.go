package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"mediaflow/internal/config"
)

func TestDataAllowlistLAN(t *testing.T) {
	a := newHybrid(t, "", "")
	const host, device, other = "192.168.1.10", "192.168.1.21", "192.168.1.22"
	const login = `{"username":"admin","password":"test-password-123"}`
	settings := func(rules []string) string {
		c := a.cfg
		c.LANEnabled = true
		c.DataAllowlist = rules
		return encodeData(t, struct {
			config.Config
			Password string `json:"lan_password"`
		}{c, "test-password-123"})
	}
	rules := []string{device, "192.168.50.0/24"}
	request(t, a, "PUT", "/api/settings", settings(rules), 200)
	saved, err := config.Load(a.dir)
	if err != nil || !slices.Equal(saved.DataAllowlist, rules) {
		t.Fatal("data allowlist did not persist", err)
	}
	a, err = New(a.dir, saved, a.db, a.queue)
	if err != nil {
		t.Fatal(err)
	}
	consoleRequest(t, a, host, device, "GET", "/api/data/status", "", nil, 401)
	consoleRequest(t, a, host, device, "POST", "/api/backups", "{}", nil, 401)
	w := consoleRequest(t, a, host, device, "POST", "/api/login", login, nil, 200)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing session")
	}
	call := func(peer, method, path, body string, status int) string {
		t.Helper()
		return consoleRequest(t, a, host, peer, method, path, body, cookies[0], status).Body.String()
	}
	for _, path := range []string{"/api/admin/status", "/api/admin/diagnostics", "/api/admin/update"} {
		call(device, "GET", path, "", 403)
	}
	for _, path := range []string{"/api/admin/startup", "/api/admin/install", "/api/admin/revoke"} {
		call(device, "POST", path, "{}", 403)
	}
	for _, tc := range []struct {
		ip      string
		allowed bool
	}{{device, true}, {"192.168.50.254", true}, {other, false}, {"192.168.51.1", false}} {
		var info struct {
			IP      string `json:"client_ip"`
			Allowed bool   `json:"data_allowed"`
			Local   bool   `json:"local"`
		}
		if err = json.Unmarshal([]byte(call(tc.ip, "GET", "/api/lan", "", 200)), &info); err != nil || info.IP != tc.ip || info.Allowed != tc.allowed || info.Local {
			t.Fatalf("wrong peer permissions for %s: %+v %v", tc.ip, info, err)
		}
		if tc.allowed {
			call(tc.ip, "GET", "/api/data/status", "", 200)
		} else {
			call(tc.ip, "GET", "/api/data/status", "", 403)
		}
	}
	for _, action := range []string{"check", "import", "cache", "share", "relocate"} {
		call(other, "POST", "/api/data/"+action, "{}", 403)
	}
	call(other, "GET", "/api/data/export?kind=rules", "", 403)
	call(other, "GET", "/api/backups", "", 403)
	call(other, "POST", "/api/backups", `{"confirm":true}`, 403)
	call(device, "POST", "/api/data/check", "{}", 200)
	call(device, "GET", "/api/data/export?kind=rules", "", 200)
	call(device, "POST", "/api/data/import", encodeData(t, dataRequest{Source: "upload", Data: encodeData(t, packSample())}), 200)
	call(device, "POST", "/api/backups", "{}", 400)
	call(device, "POST", "/api/backups", `{"confirm":true}`, 201)
	call(device, "GET", "/api/backups", "", 200)
	call(device, "POST", "/api/backups/any/restore", `{"confirm":true}`, 403)
	call(device, "POST", "/api/data/relocate", "{}", 403)
	for _, ip := range []string{other, device} {
		raw := call(ip, "GET", "/api/settings", "", 200)
		if strings.Contains(raw, "data_allowlist") {
			t.Fatal("data allowlist exposed to LAN")
		}
		var c map[string]any
		if err = json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatal(err)
		}
		for _, change := range [][]string{{ip}, {}} {
			c["data_allowlist"] = change
			call(ip, "PUT", "/api/settings", encodeData(t, c), 403)
		}
		delete(c, "data_allowlist")
		c["backup_hours"] = 24
		if ip == other {
			call(ip, "PUT", "/api/settings", encodeData(t, c), 403)
		} else {
			call(ip, "PUT", "/api/settings", encodeData(t, c), 200)
		}
	}
	saved, err = config.Load(a.dir)
	if err != nil || saved.BackupHours != 24 || !slices.Equal(saved.DataAllowlist, rules) {
		t.Fatal("saving other settings must preserve data access", err)
	}
}

func TestDataAllowlistLocalEdit(t *testing.T) {
	a := newHybrid(t, "", "")
	body := request(t, a, "GET", "/api/settings", "", 200)
	var fields map[string]any
	if err := json.Unmarshal([]byte(body), &fields); err != nil {
		t.Fatal(err)
	}
	fields["data_allowlist"] = []string{"0.0.0.0/0"}
	request(t, a, "PUT", "/api/settings", encodeData(t, fields), 400)
	fields["data_allowlist"] = []string{"192.168.50.0/24"}
	request(t, a, "PUT", "/api/settings", encodeData(t, fields), 200)
	a, err := New(a.dir, a.NextConfig, a.db, a.queue)
	if err != nil {
		t.Fatal(err)
	}
	consoleRequest(t, a, "192.168.1.10", "192.168.50.20", "GET", "/api/data/status", "", nil, 403)
	body = request(t, a, "GET", "/api/settings", "", 200)
	if !strings.Contains(body, "192.168.50.0/24") {
		t.Fatal("missing local setting")
	}
	fields["data_allowlist"] = []string{}
	request(t, a, "PUT", "/api/settings", encodeData(t, fields), 200)
	saved, err := config.Load(a.dir)
	if err != nil || len(saved.DataAllowlist) != 0 {
		t.Fatal("clearing allowlist failed", err)
	}
}
