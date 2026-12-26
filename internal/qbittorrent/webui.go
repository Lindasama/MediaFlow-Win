package qbittorrent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"time"

	"mediaflow/internal/config"
)

type torrentFile struct {
	Name     string  `json:"name"`
	Progress float64 `json:"progress"`
	Priority *int    `json:"priority"`
	Size     *int64  `json:"size"`
}

type webSession struct {
	base   string
	client *http.Client
}

func login(ctx context.Context, c config.Config) (*webSession, error) {
	base := strings.TrimRight(c.QBURL, "/")
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Jar: jar, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	s := &webSession{base: base, client: client}
	form := url.Values{"username": {c.QBUsername}, "password": {c.QBPassword}}
	body, err := s.fetch(ctx, http.MethodPost, "/api/v2/auth/login", strings.NewReader(form.Encode()), 1024)
	if err != nil {
		return nil, err
	}
	if body != nil && strings.TrimSpace(string(body)) != "Ok." {
		return nil, errors.New("qBittorrent 登录失败，请检查账号与密码")
	}
	return s, nil
}

func (s *webSession) fetch(ctx context.Context, method, path string, body io.Reader, limit int64) (data []byte, err error) {
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", s.base+"/")
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if path == "/api/v2/auth/login" && res.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("qBittorrent HTTP %d", res.StatusCode)
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("qBittorrent response too large")
	}
	return data, nil
}

func fetchFiles(ctx context.Context, c config.Config, hash string) ([]torrentFile, error) {
	s, err := login(ctx, c)
	if err != nil {
		return nil, err
	}
	return s.files(ctx, hash)
}

func (s *webSession) files(ctx context.Context, hash string) ([]torrentFile, error) {
	data, err := s.fetch(ctx, http.MethodGet, "/api/v2/torrents/files?hash="+url.QueryEscape(hash), nil, 32<<20)
	if err != nil {
		return nil, err
	}
	var files []torrentFile
	if err = json.Unmarshal(data, &files); err != nil {
		return nil, err
	}
	if files == nil {
		return nil, errors.New("empty qBittorrent response")
	}
	return files, nil
}
