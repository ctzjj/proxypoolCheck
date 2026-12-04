package app

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestParseProxypoolJSONLines(t *testing.T) {
	body := []byte(`proxies:
- {"name":"US_1","server":"1.2.3.4","port":443,"type":"trojan","password":"x","sni":""}
- {"name":"NULL","server":"NULL","port":11708,"type":"ssr","password":"x","cipher":"aes-256-cfb","protocol":"origin","obfs":"http_simple"}
`)
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected the NULL placeholder to be dropped, got %d entries", len(list))
	}
	if got := list[0].BaseInfo().Name; got != "US_1" {
		t.Fatalf("unexpected name %q", got)
	}
}

func TestParseClashYAML(t *testing.T) {
	body := []byte(`port: 7890
proxies:
  - {name: "CA 1", type: trojan, server: 5.6.7.8, port: 443, password: pw, sni: a.com}
  - {name: "CA 2", type: ss, server: 9.9.9.9, port: 8388, cipher: aes-256-gcm, password: pw}
  - {name: "unsupported", type: vless, server: 1.1.1.1, port: 443}
`)
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 proxies, got %d", len(list))
	}
	if list[0].TypeName() != "trojan" || list[1].TypeName() != "ss" || list[2].TypeName() != "vless" {
		t.Fatalf("unexpected types %q %q %q", list[0].TypeName(), list[1].TypeName(), list[2].TypeName())
	}
	if got := list[0].BaseInfo().Name; got != "CA 1" {
		t.Fatalf("expected the yaml name to be preserved, got %q", got)
	}
	if _, ok := list[2].(*ExtProxy); !ok {
		t.Fatalf("expected vless to be kept as an ExtProxy, got %T", list[2])
	}
}

// vision flow only works over raw TCP; keeping it on ws/grpc nodes makes the
// core reject the connection outright.
func TestVisionFlowDroppedOffTCP(t *testing.T) {
	body := []byte(`proxies:
  - {name: ws, type: vless, server: 1.1.1.1, port: 443, uuid: u1, network: ws, flow: xtls-rprx-vision, ws-opts: {path: /x}}
  - {name: grpc, type: vless, server: 2.2.2.2, port: 443, uuid: u2, network: grpc, flow: xtls-rprx-vision, grpc-opts: {grpc-service-name: s}}
  - {name: tcp, type: vless, server: 3.3.3.3, port: 443, uuid: u3, network: tcp, flow: xtls-rprx-vision}
`)
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("expected 3 proxies, got %d", len(list))
	}
	for i, name := range []string{"ws", "grpc"} {
		ext := list[i].(*ExtProxy)
		if _, ok := ext.CloneOptions()["flow"]; ok {
			t.Fatalf("%s node must not keep flow, got %v", name, ext.CloneOptions())
		}
	}
	if _, ok := list[2].(*ExtProxy).CloneOptions()["flow"]; !ok {
		t.Fatal("tcp node must keep flow")
	}
}

// Plain http and socks5 proxies carry traffic unencrypted and are trivial to
// fingerprint, so they never reach the pool. Every encrypted protocol stays.
func TestPlainProxiesDropped(t *testing.T) {
	body := []byte(`proxies:
  - {name: plain-http, type: http, server: 1.1.1.1, port: 8080}
  - {name: plain-socks, type: socks5, server: 2.2.2.2, port: 1080}
  - {name: keep-ss, type: ss, server: 3.3.3.3, port: 8388, cipher: aes-256-gcm, password: p}
  - {name: keep-ssr, type: ssr, server: 4.4.4.4, port: 8389, cipher: aes-256-cfb, password: p, protocol: origin, obfs: plain}
  - {name: keep-vmess, type: vmess, server: 5.5.5.5, port: 443, uuid: u1, cipher: auto}
  - {name: keep-vless, type: vless, server: 6.6.6.6, port: 443, uuid: u2}
  - {name: keep-trojan, type: trojan, server: 7.7.7.7, port: 443, password: p}
`)
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	got := make([]string, 0, len(list))
	for _, p := range list {
		got = append(got, p.BaseInfo().Name)
	}
	want := []string{"keep-ss", "keep-ssr", "keep-vmess", "keep-vless", "keep-trojan"}
	if len(got) != len(want) {
		t.Fatalf("expected %v, got %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("expected %v, got %v", want, got)
		}
	}
}

// Meta-only protocols must survive parsing and carry their options through.
func TestExtProxyKeepsOptions(t *testing.T) {
	body := []byte(`proxies:
  - {name: "hy2", type: hysteria2, server: 5.6.7.8, port: 443, password: pw, sni: b.com, skip-cert-verify: true, obfs: salamander, obfs-password: x}
  - {name: "at", type: anytls, server: 9.9.9.9, port: 8443, password: pw}
`)
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 proxies, got %d", len(list))
	}
	ext, ok := list[0].(*ExtProxy)
	if !ok {
		t.Fatalf("expected ExtProxy, got %T", list[0])
	}
	opts := ext.CloneOptions()
	if opts["obfs"] != "salamander" || opts["sni"] != "b.com" {
		t.Fatalf("options were not preserved: %v", opts)
	}
	if list[0].Identifier() == list[1].Identifier() {
		t.Fatal("identifiers must differ between proxies")
	}
}

func TestParseBase64LinkList(t *testing.T) {
	links := strings.Join([]string{
		"trojan://pass@1.2.3.4:443#trojan-one",
		"ss://YWVzLTI1Ni1nY206c2VjcmV0@5.6.7.8:8388#ss-one",
	}, "\n")
	body := []byte(base64.StdEncoding.EncodeToString([]byte(links)))

	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 proxies, got %d", len(list))
	}
	if list[0].TypeName() != "trojan" || list[1].TypeName() != "ss" {
		t.Fatalf("unexpected types %q %q", list[0].TypeName(), list[1].TypeName())
	}
}

func TestParsePlainLinkList(t *testing.T) {
	body := []byte("trojan://pass@1.2.3.4:443#one\n\n# comment\nvmess://not-base64\n")
	list, err := parseProxiesBody(body)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("expected 1 proxy, got %d", len(list))
	}
}

func TestParseRejectsGarbage(t *testing.T) {
	if _, err := parseProxiesBody([]byte("<html><body>404 not found</body></html>")); err == nil {
		t.Fatal("expected an error for a non-subscription payload")
	}
	if _, err := parseProxiesBody([]byte("   \n\t ")); err == nil {
		t.Fatal("expected an error for an empty payload")
	}
}

func TestFormatURL(t *testing.T) {
	cases := map[string]string{
		"https://example.com":                              "https://example.com/clash/proxies",
		"https://example.com/clash/proxies":                "https://example.com/clash/proxies",
		"https://example.com/clash/proxies?type=vmess":     "https://example.com/clash/proxies?type=vmess",
		"http://1.2.3.4:12580/":                            "http://1.2.3.4:12580/clash/proxies",
		"https://raw.githubusercontent.com/a/b/clash.yaml": "https://raw.githubusercontent.com/a/b/clash.yaml",
		"https://example.com/sub.txt":                      "https://example.com/sub.txt",
	}
	for in, want := range cases {
		if got := formatURL(in); got != want {
			t.Errorf("formatURL(%q) = %q, want %q", in, got, want)
		}
	}
}
