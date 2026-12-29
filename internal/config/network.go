package config

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

func (c Config) RetryCount() int {
	if c.NetworkRetries == nil {
		return 2
	}
	return *c.NetworkRetries
}

// The empty override follows future changes to the shared proxy. An explicit
// direct connection must ignore both that proxy and OS proxy variables.
func (c Config) ProxyFor(provider string) string {
	switch override := c.ProviderProxies[provider]; override {
	case "":
		return c.Proxy
	case "direct":
		return ""
	default:
		return override
	}
}

func (c Config) ValidateNetwork() error {
	if n := c.RetryCount(); n < 0 || n > 3 {
		return errors.New("网络重试次数应为 0 至 3")
	}
	if !validProxy(c.Proxy) {
		return errors.New("默认代理地址无效，请填写 HTTP、HTTPS 或 SOCKS5 代理地址")
	}
	for provider, proxy := range c.ProviderProxies {
		if !ValidProvider(provider) {
			return errors.New("未知的代理数据源")
		}
		if proxy != "direct" && !validProxy(proxy) {
			return fmt.Errorf("%s 独立代理地址无效，请核对协议、主机和端口", provider)
		}
	}
	return nil
}

func validProxy(raw string) bool {
	if raw == "" {
		return true
	}
	if len(raw) > 2048 || strings.ContainsAny(raw, "?#\r\n\t ") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || strings.HasSuffix(u.Host, ":") || u.Path != "" && u.Path != "/" ||
		(u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "socks5") {
		return false
	}
	if port := u.Port(); port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		return err == nil && n > 0
	}
	return true
}
