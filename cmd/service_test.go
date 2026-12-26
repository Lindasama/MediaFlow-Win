package main

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/cookiejar"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"mediaflow/internal/config"
)

func TestServiceLifecycle(t *testing.T) {
	dir := t.TempDir()
	c, err := config.LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	c.Port = l.Addr().(*net.TCPAddr).Port
	key, err := bcrypt.GenerateFromPassword([]byte("admin-lifecycle"), 10)
	if err != nil {
		t.Fatal(err)
	}
	c.LANEnabled = true
	c.LANKey = string(key)
	if err = c.Save(dir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serve(ctx, l, dir, c) }()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 3 * time.Second}
	call := func(method, path, body string) (int, error) {
		req, err := http.NewRequestWithContext(ctx, method, "http://"+address(c.Port)+"/api/"+path, strings.NewReader(body))
		if err != nil {
			return 0, err
		}
		req.Header.Set("X-MediaFlow", "console")
		res, err := client.Do(req)
		if err != nil {
			return 0, err
		}
		return res.StatusCode, res.Body.Close()
	}
	login := func() {
		if code, err := call("POST", "login", `{"username":"admin","password":"admin-lifecycle"}`); err != nil || code != 200 {
			t.Fatal(code, err)
		}
	}
	login()
	for _, action := range []string{"restart", "shutdown"} {
		if code, err := call("POST", "service", fmt.Sprintf(`{"action":"%s","confirm":true}`, action)); err != nil || code != 202 {
			t.Fatal(action, code, err)
		}
		if action == "restart" {
			for {
				code, err := call("GET", "dashboard", "")
				if err == nil && code == 401 {
					break
				}
				if ctx.Err() != nil {
					t.Fatal("service failed to restart", err)
				}
				time.Sleep(40 * time.Millisecond)
			}
			login()
			if code, err := call("GET", "dashboard", ""); err != nil || code != 200 {
				t.Fatal(code, err)
			}
		}
	}
	select {
	case err := <-done:
		if err != nil || ctx.Err() != nil {
			t.Fatal("service failed to exit", err, ctx.Err())
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	check, err := net.Listen("tcp4", address(c.Port))
	if err != nil {
		t.Fatal("listener not released", err)
	}
	if err = check.Close(); err != nil {
		t.Fatal(err)
	}
}
