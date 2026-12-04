package app

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/ghodss/yaml"
	"github.com/ssrlive/proxypool/pkg/proxy"
)

// parseProxiesBody turns a subscription payload into proxies.
//
// Supported payloads:
//   - proxypool /clash/proxies output: a "proxies:" header followed by
//     "- {json}" lines
//   - a Clash config or provider file with a proxies: list of maps
//   - one proxy link per line (ss/ssr/vmess/trojan), optionally base64 encoded
//
// Anything that is not understood is skipped rather than failing the whole
// source, so one bad entry cannot discard an otherwise useful payload.
func parseProxiesBody(body []byte) (proxy.ProxyList, error) {
	text := strings.TrimSpace(string(body))
	if text == "" {
		return nil, fmt.Errorf("empty response body")
	}

	if decoded, ok := decodeBase64Subscription(text); ok {
		text = decoded
	}

	if list := parseClashYAML(text); len(list) > 0 {
		return filterUsable(list), nil
	}

	list := parseLineFormat(text)
	if len(list) == 0 {
		return nil, fmt.Errorf("no supported proxy found in response")
	}
	return filterUsable(list), nil
}

// filterUsable drops the placeholder node proxypool emits for empty pools and
// any entry that lost its server while parsing.
func filterUsable(list proxy.ProxyList) proxy.ProxyList {
	out := make(proxy.ProxyList, 0, len(list))
	for _, p := range list {
		if pp, ok := usableProxy(p); ok {
			out = append(out, pp)
		}
	}
	return out
}

// decodeBase64Subscription unwraps the base64 encoding used by v2ray style
// subscriptions. It only accepts payloads that decode to readable text
// containing at least one proxy link, so plain base64 blobs of unrelated data
// are left alone.
func decodeBase64Subscription(text string) (string, bool) {
	compact := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, text)
	if compact == "" {
		return "", false
	}
	if strings.Contains(compact, "://") || strings.Contains(compact, "{") {
		return "", false
	}

	encodings := []*base64.Encoding{
		base64.StdEncoding,
		base64.RawStdEncoding,
		base64.URLEncoding,
		base64.RawURLEncoding,
	}
	for _, enc := range encodings {
		decoded, err := enc.DecodeString(compact)
		if err != nil || len(decoded) == 0 || !utf8.Valid(decoded) {
			continue
		}
		s := string(decoded)
		if strings.Contains(s, "://") {
			return strings.TrimSpace(s), true
		}
	}
	return "", false
}

// parseClashYAML handles full Clash configs and provider files.
func parseClashYAML(text string) proxy.ProxyList {
	var doc struct {
		Proxies []map[string]interface{} `json:"proxies"`
	}
	if err := yaml.Unmarshal([]byte(text), &doc); err != nil || len(doc.Proxies) == 0 {
		return nil
	}

	out := make(proxy.ProxyList, 0, len(doc.Proxies))
	for _, item := range doc.Proxies {
		p := safeClashProxy(item)
		if p != nil {
			out = append(out, p)
		}
	}
	return out
}

func safeClashProxy(item map[string]interface{}) (p proxy.Proxy) {
	name, _ := item["name"].(string)
	typ, ok := item["type"].(string)
	if !ok {
		return nil
	}
	if extTypes[typ] {
		ext := NewExtProxy(item)
		if ext.Base.Server == "" || ext.Base.Port == 0 {
			return nil
		}
		return ext
	}
	defer func() {
		if recover() != nil {
			p = nil
		}
	}()

	pp, err := proxy.ParseProxyFromClashProxy(item)
	if err != nil || pp == nil {
		return nil
	}
	if name != "" {
		pp.SetName(name)
		return pp
	}
	info := pp.BaseInfo()
	pp.SetName(fmt.Sprintf("%s-%s:%d", pp.TypeName(), info.Server, info.Port))
	return pp
}

// extTypes lists the protocols proxypool has no native type for; they are kept
// as ExtProxy and dialed by the Meta core.
var extTypes = map[string]bool{
	"vless":     true,
	"hysteria2": true,
	"hysteria":  true,
	"anytls":    true,
	"tuic":      true,
	// Plain http and socks5 entries are deliberately absent: they carry
	// traffic unencrypted, are trivial to fingerprint and get blocked
	// quickly, so a pool built from them goes stale within minutes.
}

// parseLineFormat handles "- {json}" lines and raw proxy links.
func parseLineFormat(text string) proxy.ProxyList {
	var out proxy.ProxyList
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.TrimSuffix(raw, "\r"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasSuffix(line, ":") {
			continue
		}
		if strings.HasPrefix(line, "- ") || line == "-" {
			line = strings.TrimSpace(strings.TrimPrefix(line, "-"))
		}
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		if strings.HasPrefix(line, "{") {
			if p := parseJSONLine(line); p != nil {
				out = append(out, p)
			}
			continue
		}
		if strings.Contains(line, "://") {
			if p := safeLinkProxy(line); p != nil {
				out = append(out, p)
			}
		}
	}
	return out
}

// safeLinkProxy parses one proxy link.
//
// proxy.ParseProxyFromLink is deliberately not used: it looks the server up in
// the GeoIP database, and that database is not shipped with this build (the
// embedded asset is only a loader stub), so every lookup would panic. The
// per-protocol parsers below do not touch GeoIP.
// parseJSONLine decodes a proxypool style single line JSON object. Meta-only
// protocols are routed to ExtProxy so they survive the pipeline.
func parseJSONLine(line string) (p proxy.Proxy) {
	defer func() {
		if recover() != nil {
			p = nil
		}
	}()

	var opts map[string]interface{}
	if err := json.Unmarshal([]byte(line), &opts); err != nil {
		return nil
	}
	typ, _ := opts["type"].(string)
	if extTypes[typ] {
		e := NewExtProxy(opts)
		if e.Base.Server == "" || e.Base.Port == 0 {
			return nil
		}
		return e
	}
	if pp, ok := convert2Proxy(line); ok {
		return pp
	}
	return nil
}

func safeLinkProxy(link string) (p proxy.Proxy) {
	defer func() {
		if recover() != nil {
			p = nil
		}
	}()

	var (
		pp  proxy.Proxy
		err error
	)
	switch {
	case strings.HasPrefix(link, "ssr://"):
		pp, err = proxy.ParseSSRLink(link)
	case strings.HasPrefix(link, "vmess://"):
		pp, err = proxy.ParseVmessLink(link)
	case strings.HasPrefix(link, "ss://"):
		pp, err = proxy.ParseSSLink(link)
	case strings.HasPrefix(link, "trojan://"), strings.HasPrefix(link, "trojan-go://"):
		pp, err = proxy.ParseTrojanLink(link)
	default:
		return nil
	}
	if err != nil || pp == nil {
		return nil
	}
	if pp.BaseInfo().Name == "" {
		info := pp.BaseInfo()
		pp.SetName(fmt.Sprintf("%s-%s:%d", pp.TypeName(), info.Server, info.Port))
	}
	return pp
}

// usableProxy filters the placeholder nodes proxypool emits for empty pools.
func usableProxy(p proxy.Proxy) (proxy.Proxy, bool) {
	if p == nil {
		return nil, false
	}
	info := p.BaseInfo()
	if info.Name == "NULL" || info.Server == "NULL" || info.Server == "" || info.Port == 0 {
		return nil, false
	}
	return p, true
}
