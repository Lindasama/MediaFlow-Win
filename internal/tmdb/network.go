package tmdb

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"syscall"
	"time"

	"mediaflow/internal/config"
)

const requestBudget = 25 * time.Second

// Keep a connection pool per route. Provider selection follows the origin
// of the request, including a fallback, alias lookup or CDN image.
func metadataClients(cfg config.Config) (map[string]*http.Client, error) {
	if err := cfg.ValidateNetwork(); err != nil {
		return nil, err
	}
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("无法创建刮削网络连接")
	}
	pools := map[string]*http.Client{}
	clients := map[string]*http.Client{}
	for _, provider := range []string{"tmdb", "bangumi", "anilist"} {
		address := cfg.ProxyFor(provider)
		if pools[address] == nil {
			tr := base.Clone()
			tr.Proxy = nil
			if address != "" {
				u, err := url.Parse(address)
				if err != nil {
					return nil, errors.New("代理地址无效")
				}
				tr.Proxy = http.ProxyURL(u)
				// CONNECT failures otherwise lose the HTTP status when the
				// transport replaces the response with the proxy's reason text.
				tr.OnProxyConnectResponse = func(_ context.Context, _ *url.URL, _ *http.Request, res *http.Response) error {
					if res.StatusCode != http.StatusOK {
						return &HTTPError{Status: res.StatusCode, Service: "代理"}
					}
					return nil
				}
			}
			pools[address] = &http.Client{Transport: tr, Timeout: requestBudget, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		}
		clients[provider] = pools[address]
	}
	return clients, nil
}

func timedOut(err error) bool {
	var n net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &n) && n.Timeout() || windowsSocket(err, 10060)
}

// Winsock returns native WSA codes rather than the POSIX errno constants.
func windowsSocket(err error, code syscall.Errno) bool {
	return runtime.GOOS == "windows" && errors.Is(err, code)
}

func interrupted(err error) bool {
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		windowsSocket(err, 10053) || windowsSocket(err, 10054) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE)
}

func transient(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	var status *HTTPError
	if errors.As(err, &status) {
		return status.Status == 408 || status.Status == 504
	}
	var cert *tls.CertificateVerificationError
	return !errors.As(err, &cert) && (timedOut(err) || interrupted(err))
}

// Do not echo URLs, query strings, server-supplied text or proxy credentials.
func networkMessage(err error) string {
	var status *HTTPError
	var cert *tls.CertificateVerificationError
	var dns *net.DNSError
	switch {
	case errors.As(err, &status):
		switch status.Status {
		case 401:
			return "HTTP 401，检查 API 密钥"
		case 403:
			return "HTTP 403，访问被拒绝"
		case 407:
			return "HTTP 407，检查代理账号和密码"
		case 429:
			return "HTTP 429，数据源限流，请稍后再试"
		}
		return fmt.Sprintf("HTTP %d，请检查服务可用性", status.Status)
	case errors.Is(err, context.Canceled):
		return "请求已取消"
	case errors.As(err, &cert):
		return "TLS 证书验证失败，请检查证书与系统时间"
	case timedOut(err):
		if strings.Contains(err.Error(), "TLS handshake timeout") {
			return "TLS 握手超时，请检查网络或代理"
		}
		return "请求超时，请检查网络或代理"
	case errors.As(err, &dns):
		return "域名解析失败，请检查 DNS 和代理地址"
	case errors.Is(err, syscall.ECONNREFUSED) || windowsSocket(err, 10061):
		return "连接被拒绝，请检查服务地址和端口"
	case interrupted(err):
		return "连接提前中断，请检查网络或代理"
	}
	return "连接失败或响应异常，请检查线路和数据源"
}

// Only metadata reads reach this layer. The two POST forms are read-only
// GraphQL and Bangumi searches. Recreate their bodies for every replay.
func (c *Client) fetch(req *http.Request, provider, service string, limit int64) ([]byte, error) {
	client := c.clients[provider]
	if client == nil {
		return nil, errors.New("未知数据源")
	}
	parent := req.Context()
	step, preview := parent.Value(previewKey{}).(previewStep)
	budget := requestBudget
	if preview {
		budget = step.batch.timeout()
	}
	ctx, cancel := context.WithTimeout(parent, budget)
	defer cancel()
	deadline, _ := ctx.Deadline()
	var last error
	attempt := 0
	for {
		if err := ctx.Err(); err != nil {
			last = err
			break
		}
		if service == "anilist" {
			if err := aniGate.wait(ctx); err != nil {
				last = err
				break
			}
		}
		// All attempts share the original budget, including backoff. Reserve
		// time for a second connection without extending a short caller limit.
		remaining := time.Until(deadline)
		allowance := remaining
		if attempt < c.retries && remaining > 2*time.Second {
			allowance = min(12*time.Second, remaining*3/5)
		}
		child, stop := context.WithTimeout(ctx, allowance)
		r := req.Clone(child)
		if attempt > 0 && req.Body != nil && req.Body != http.NoBody {
			if req.GetBody == nil {
				stop()
				break
			}
			var err error
			r.Body, err = req.GetBody()
			if err != nil {
				stop()
				return nil, errors.New("无法重新读取查询参数")
			}
		}
		r.Header.Set("User-Agent", "MediaFlow-Win/1.6.4 (Windows; personal media organizer)")
		data, err := fetchOnce(client, r, service, limit)
		stop()
		if err == nil {
			return data, nil
		}
		last = err
		if ctx.Err() != nil || attempt >= c.retries || !transient(err) {
			break
		}
		delay := 250 * time.Millisecond << attempt
		if time.Until(deadline) <= delay+150*time.Millisecond {
			break
		}
		attempt++
		ReportPreview(parent, fmt.Sprintf("%s · 网络重试 %d/%d", service, attempt, c.retries))
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if parent.Err() != nil {
		return nil, parent.Err()
	}
	if preview && timedOut(last) {
		return nil, fmt.Errorf("%s 预演请求超时（限时 %s），请检查网络或代理后重试", service, budget)
	}
	var status *HTTPError
	if errors.As(last, &status) {
		return nil, status
	}
	if errors.Is(last, errOversized) {
		return nil, errOversized
	}
	return nil, &networkFailure{cause: last, message: fmt.Sprintf("%s %s（重试 %d 次）", service, networkMessage(last), attempt)}
}

type networkFailure struct {
	cause   error
	message string
}

func (e *networkFailure) Error() string { return e.message }
func (e *networkFailure) Unwrap() error { return e.cause }

var errOversized = errors.New("metadata response too large")

func fetchOnce(client *http.Client, req *http.Request, service string, limit int64) (data []byte, err error) {
	res, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			return nil, u.Err
		}
		return nil, err
	}
	defer func() { err = errors.Join(err, res.Body.Close()) }()
	if res.StatusCode != http.StatusOK {
		if service == "anilist" && res.StatusCode == 429 {
			aniGate.backoff(res.Header.Get("Retry-After"))
		}
		return nil, &HTTPError{Status: res.StatusCode, Service: service}
	}
	if res.ContentLength > limit {
		return nil, errOversized
	}
	data, err = io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errOversized
	}
	return data, nil
}
