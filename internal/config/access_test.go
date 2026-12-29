package config

import (
	"net/netip"
	"testing"
)

func TestDataNetworks(t *testing.T) {
	c := defaults()
	c.Token = "test"
	dir := t.TempDir()
	if networks, err := c.DataNetworks(); err != nil || len(networks) != 0 {
		t.Fatal("new installs must be local only", err)
	}
	c.DataAllowlist = []string{"192.168.50.4", "10.0.0.0/8", "172.16.0.0/12", "192.168.1.0/24"}
	networks, err := c.DataNetworks()
	if err != nil || len(networks) != 4 || networks[0] != netip.MustParsePrefix("192.168.50.4/32") {
		t.Fatal(networks, err)
	}
	if err = c.Validate(dir); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range [][]string{
		{""}, {"*"}, {"localhost"}, {"192.168.50.0/33"}, {"192.168.50.5/24"},
		{"0.0.0.0/0"}, {"127.0.0.1"}, {"192.168.0.0/15"}, {"172.16.0.0/11"},
		{"10.0.0.0/7"}, {"10.1.2.3", "172.32.1.2"}, {"203.0.113.2/32"},
		{"::1"}, {"::ffff:192.168.1.2"}, {"fc00::/7"}, {"10.0.0.1", "10.0.0.1/32"},
		make([]string, 65),
	} {
		c.DataAllowlist = invalid
		if err = c.Validate(dir); err == nil {
			t.Errorf("accepted invalid data allowlist %q", invalid)
		}
	}
}
