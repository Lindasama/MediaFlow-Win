package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"os"
	"testing"
	"time"

	"mediaflow/internal/config"
)

func TestReloadPausedConsole(t *testing.T) {
	dir := t.TempDir()
	c, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.Port = listener.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	done := make(chan error, 1)
	go func() { done <- serve(ctx, listener, dir, c) }()
	defer func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	}()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	call := func(method, path string, body []byte) ([]byte, error) {
		r, err := http.NewRequestWithContext(ctx, method, "http://"+address(c.Port)+"/api/"+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		r.Header.Set("X-MediaFlow", "console")
		resp, err := client.Do(r)
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(resp.Body)
		if err = errors.Join(err, resp.Body.Close()); err != nil {
			return nil, err
		}
		if resp.StatusCode != 200 {
			return nil, errors.New(resp.Status)
		}
		return b, nil
	}
	if _, err := call("POST", "queue", []byte(`{"paused":true}`)); err != nil {
		t.Fatal(err)
	}
	next := c
	next.ScanMinutes = 47
	next.LANEnabled = true
	const password = "test-admin-456!"
	data, err := json.Marshal(struct {
		config.Config
		Password string `json:"lan_password"`
	}{next, password})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call("PUT", "settings", data); err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := call("POST", "login", []byte(`{"username":"admin","password":"test-admin-456!"}`)); err != nil {
			if ctx.Err() != nil {
				t.Fatal(err)
			}
			time.Sleep(50 * time.Millisecond)
			continue
		}
		b, err := call("GET", "dashboard", nil)
		if err == nil {
			var state struct {
				Paused  bool `json:"paused"`
				Minutes int  `json:"scan_minutes"`
			}
			if err := json.Unmarshal(b, &state); err != nil {
				t.Fatal(err)
			}
			if state.Minutes == 47 {
				if !state.Paused {
					t.Fatal("reload resumed paused queue")
				}
				body, err := call("GET", "lan", nil)
				if err != nil {
					t.Fatal(err)
				}
				var access struct {
					Enabled bool `json:"enabled"`
				}
				if err := json.Unmarshal(body, &access); err != nil || !access.Enabled {
					t.Fatal("expected LAN access after same-port reload", err)
				}
				if host := os.Getenv("MEDIAFLOW_LAN_TEST_IP"); host != "" {
					testLANListener(t, ctx, client, host, c.Port, password)
				}
				return
			}
		}
		if ctx.Err() != nil {
			t.Fatal("service did not reload", err)
		}
		time.Sleep(30 * time.Millisecond)
	}
}

// The optional network check only connects to a private IPv4 address actually
// assigned to this computer, using the temporary test service and credentials.
func testLANListener(t *testing.T, ctx context.Context, client *http.Client, host string, port int, key string) {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	ip := net.ParseIP(host).To4()
	found := false
	for _, addr := range addrs {
		if local, ok := addr.(*net.IPNet); ok && ip.IsPrivate() && ip.Equal(local.IP) {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("expected an assigned private IPv4 address")
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	for _, tc := range []struct {
		path string
		auth bool
		want int
	}{{"/", false, 303}, {"/login.html", false, 200}, {"/api/dashboard", false, 401}, {"/api/login", false, 200}, {"/", true, 200}, {"/api/dashboard", true, 200}} {
		method := http.MethodGet
		var body io.Reader
		if tc.path == "/api/login" {
			method = http.MethodPost
			data, err := json.Marshal(map[string]string{"username": "admin", "password": key})
			if err != nil {
				t.Fatal(err)
			}
			body = bytes.NewReader(data)
		}
		req, err := http.NewRequestWithContext(ctx, method, fmt.Sprintf("http://%s:%d%s", host, port, tc.path), body)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-MediaFlow", "console")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if err := res.Body.Close(); err != nil {
			t.Fatal(err)
		}
		t.Logf("LAN %s authenticated=%t status=%d", tc.path, tc.auth, res.StatusCode)
		if res.StatusCode != tc.want {
			t.Fatal("unexpected LAN response")
		}
	}
}
