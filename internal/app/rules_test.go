package app

import (
	"strings"
	"testing"
)

// The mixed proxy decides between DIRECT and the selected node with this call,
// so it has to classify domains and IP literals correctly under both strategies.
func TestShouldDirectRouting(t *testing.T) {
	rm := &RuleManager{
		domains: NewDomainMatcher(),
		ips:     NewIPMatcher(),
	}
	rm.domains.LoadFromReader(strings.NewReader("baidu.com\nqq.com\n"))
	rm.ips.LoadFromReader(strings.NewReader("1.2.4.0/24\n114.114.114.0/24\n"))

	rm.SetStrategy("china_bypass")

	direct := []string{
		"www.baidu.com:443",
		"baidu.com:80",
		"im.qq.com:443",
		"1.2.4.8:53",
		"114.114.114.114:53",
		// .cn is built in
		"example.cn:443",
	}
	for _, addr := range direct {
		if !rm.ShouldDirect(addr) {
			t.Errorf("%s should be routed direct", addr)
		}
	}

	proxied := []string{
		"www.google.com:443",
		"api.ipify.org:443",
		"8.8.8.8:53",
		"notbaidu.com:443",
	}
	for _, addr := range proxied {
		if rm.ShouldDirect(addr) {
			t.Errorf("%s should not be routed direct", addr)
		}
	}

	// Under all_proxy everything goes through the node.
	rm.SetStrategy("all_proxy")
	for _, addr := range direct {
		if rm.ShouldDirect(addr) {
			t.Errorf("%s must be proxied under all_proxy", addr)
		}
	}
}
