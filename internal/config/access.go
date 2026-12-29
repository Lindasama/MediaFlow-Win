package config

import (
	"errors"
	"fmt"
	"net/netip"
)

var privateNetworks = [...]netip.Prefix{
	netip.MustParsePrefix("10.0.0.0/8"),
	netip.MustParsePrefix("172.16.0.0/12"),
	netip.MustParsePrefix("192.168.0.0/16"),
}

// DataNetworks accepts only private IPv4 ranges supported by the tcp4 listener.
// Reject host bits instead of silently widening a single address to a subnet.
func (c Config) DataNetworks() ([]netip.Prefix, error) {
	if len(c.DataAllowlist) > 64 {
		return nil, errors.New("数据管理白名单最多可填写 64 条")
	}
	networks := make([]netip.Prefix, 0, len(c.DataAllowlist))
	seen := make(map[netip.Prefix]bool)
	for i, rule := range c.DataAllowlist {
		p, err := netip.ParsePrefix(rule)
		if err != nil {
			ip, e := netip.ParseAddr(rule)
			if e != nil || !ip.Is4() {
				return nil, fmt.Errorf("数据管理白名单第 %d 条请填写内网 IPv4 地址或 CIDR 网段", i+1)
			}
			p = netip.PrefixFrom(ip, 32)
		}
		if p != p.Masked() {
			return nil, fmt.Errorf("数据管理白名单第 %d 条含主机位，请填写网段 %s 或去掉斜杠和前缀长度以仅授权单个 IP", i+1, p.Masked())
		}
		private := false
		for _, block := range privateNetworks {
			if block.Contains(p.Addr()) && p.Bits() >= block.Bits() {
				private = true
				break
			}
		}
		if !private {
			return nil, fmt.Errorf("数据管理白名单第 %d 条必须在 10.0.0.0/8、172.16.0.0/12 或 192.168.0.0/16 以内", i+1)
		}
		if seen[p] {
			return nil, fmt.Errorf("数据管理白名单第 %d 条与前面的规则重复", i+1)
		}
		seen[p] = true
		networks = append(networks, p)
	}
	return networks, nil
}
