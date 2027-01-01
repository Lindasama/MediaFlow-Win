package server

import (
	"errors"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"net"
	"net/http"
	"net/netip"
	"strings"

	"mediaflow/internal/config"
	"mediaflow/internal/qbittorrent"
)

func peerIP(r *http.Request) net.IP {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return nil
	}
	return net.ParseIP(host)
}

func localConsole(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	return peerIP(r).IsLoopback() && (host == "127.0.0.1" || host == "localhost" || host == "::1")
}

func (a *App) authorize(w http.ResponseWriter, r *http.Request) bool {
	local := localConsole(r)
	if local && (!a.cfg.LANEnabled || r.URL.Path == qbittorrent.WebhookPath) {
		return true
	}
	// Check the real TCP endpoints, independent of any forwarded headers.
	addr, ok := r.Context().Value(http.LocalAddrContextKey).(*net.TCPAddr)
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if !local && (!a.cfg.LANEnabled || a.cfg.LANKey == "" || !ok || !addr.IP.IsPrivate() ||
		!addr.IP.Equal(net.ParseIP(host)) || !peerIP(r).IsPrivate() || r.URL.Path == qbittorrent.WebhookPath) {
		fail(w, 403, errors.New("请使用本机地址或已启用的局域网 IP 访问"))
		return false
	}
	switch r.URL.Path {
	case "/login.html", "/login.js", "/login.css", "/api/login", "/favicon.png", "/favicon.ico", "/login-background":
		return true
	}
	if a.auth.valid(r) {
		return true
	}
	if r.Method == "GET" && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
		http.Redirect(w, r, "/login.html", http.StatusSeeOther)
	} else {
		fail(w, 401, errors.New("请先登录 RinSort"))
	}
	return false
}

func (a *App) configureAccess(r *http.Request, c *config.Config, password string) error {
	c.LANKey = ""
	if c.LANEnabled != a.cfg.LANEnabled && !localConsole(r) {
		return errors.New("请在部署电脑上通过 127.0.0.1 切换局域网访问")
	}
	if !c.LANEnabled {
		return nil
	}
	if a.cfg.LANEnabled && password == "" && len(a.cfg.LANKey) != 32 {
		c.LANKey = a.cfg.LANKey
		return nil
	}
	if a.cfg.LANEnabled && password == "" {
		password = a.cfg.LANKey
	}
	if len([]rune(strings.TrimSpace(password))) < 8 || len(password) > 72 || password == c.Token {
		return errors.New("请设置至少 8 个字符、最多 72 字节且不同于 Webhook 令牌的密码")
	}
	key, err := bcrypt.GenerateFromPassword([]byte(password), 12)
	if err != nil {
		return err
	}
	c.LANKey = string(key)
	return nil
}

// ServeHTTP has already verified the listener, Host and login session.
// The extra data permission is checked against the TCP peer on every request.
func (a *App) dataAllowed(r *http.Request) bool {
	if localConsole(r) {
		return true
	}
	ip, ok := netip.AddrFromSlice(peerIP(r))
	if !ok || !a.cfg.LANEnabled {
		return false
	}
	for _, prefix := range a.dataNets {
		if prefix.Contains(ip.Unmap()) {
			return true
		}
	}
	return false
}

func (a *App) lanInfo(w http.ResponseWriter, r *http.Request) {
	info := object{"local": localConsole(r), "enabled": a.cfg.LANEnabled, "client_ip": peerIP(r).String(), "data_allowed": a.dataAllowed(r)}
	if localConsole(r) && a.cfg.LANEnabled {
		addrs, err := net.InterfaceAddrs()
		if err != nil {
			fail(w, 500, err)
			return
		}
		var urls []string
		for _, addr := range addrs {
			ip, _, ok := strings.Cut(addr.String(), "/")
			if ok && net.ParseIP(ip).To4().IsPrivate() {
				urls = append(urls, fmt.Sprintf("http://%s:%d/", ip, a.cfg.Port))
			}
		}
		info["urls"] = urls
	}
	respond(w, 200, info)
}
