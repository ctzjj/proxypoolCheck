package app

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ssrlive/proxypool/pkg/proxy"
)

// QueryFilter mirrors the query parameters accepted by /clash/proxies and
// /surge/proxies. The behaviour matches proxypool's provider filters so
// existing subscription urls keep working.
type QueryFilter struct {
	Types      string
	Country    string
	NotCountry string
	Speed      string
	Filter     string
}

func (f QueryFilter) IsZero() bool {
	return f.Types == "" && f.Country == "" && f.NotCountry == "" && f.Speed == "" && f.Filter == ""
}

func (f QueryFilter) matchType(p proxy.Proxy) bool {
	if f.Types == "" || f.Types == "all" {
		return true
	}
	for _, t := range strings.Split(f.Types, ",") {
		if p.TypeName() == strings.TrimSpace(t) {
			return true
		}
	}
	return false
}

func (f QueryFilter) matchCountry(name string) bool {
	if f.Country != "" && f.Country != "all" {
		ok := false
		for _, c := range strings.Split(f.Country, ",") {
			if c = strings.TrimSpace(c); c != "" && strings.Contains(name, c) {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if f.NotCountry != "" {
		for _, c := range strings.Split(f.NotCountry, ",") {
			if c = strings.TrimSpace(c); c != "" && strings.Contains(name, c) {
				return false
			}
		}
	}
	return true
}

func (f QueryFilter) matchKeyword(name string) bool {
	switch f.Filter {
	case "", "all":
		return true
	case "r":
		return strings.Contains(name, "Relay")
	case "p":
		return strings.Contains(name, "Pool")
	case "rp":
		return strings.Contains(name, "Pool") || strings.Contains(name, "Relay")
	case "nr":
		return !strings.Contains(name, "Relay")
	}
	return true
}

// speedRange parses the speed query value ("min,max" or "min") into Mbps.
// The second return value reports whether the filter is active at all.
func speedRange(value string) (min, max float64, active bool) {
	min, max = 0, 1000
	if value == "" {
		return min, max, false
	}
	parts := strings.Split(value, ",")
	if v, err := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64); err == nil {
		min = v
	}
	if len(parts) > 1 {
		if v, err := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64); err == nil {
			max = v
		}
	}
	return min, max, true
}

// speedTag strips the " |NN.NNMb" suffix a previous run may have appended.
func speedTag(name string) (string, bool) {
	idx := strings.Index(name, " |")
	if idx < 0 {
		return name, false
	}
	return name[:idx], true
}

// selectProxies applies the query filter and, when a speed test has run, tags
// names with the measured speed. The name mutation matches proxypool so the
// rendered configs look the same.
func selectProxies(list proxy.ProxyList, f QueryFilter) proxy.ProxyList {
	out := make(proxy.ProxyList, 0, len(list))
	speedMin, speedMax, speedFilter := speedRange(f.Speed)
	applySpeed := ProxyStats.HasSpeed

	for _, p := range list {
		if p == nil {
			continue
		}
		name := p.BaseInfo().Name
		base, _ := speedTag(name)

		if !f.matchType(p) || !f.matchCountry(name) || !f.matchKeyword(name) {
			continue
		}

		if applySpeed && speedFilter {
			speed, ok := ProxyStats.Speed(p.Identifier())
			if !ok || speed == 0 {
				if speedMin != 0 {
					continue
				}
				p.SetName(base)
			} else if speed > speedMin && speed < speedMax {
				p.SetName(fmt.Sprintf("%s |%5.2fMb", base, speed))
			} else {
				continue
			}
		} else if _, tagged := speedTag(name); tagged {
			p.SetName(base)
		}
		out = append(out, p)
	}
	return out
}

// nullProxy keeps Clash from failing on an empty provider file.
const nullProxy = `- {"name":"NULL","server":"NULL","port":11708,"type":"ssr","country":"NULL","password":"sEscPBiAD9K$\u0026@79","cipher":"aes-256-cfb","protocol":"origin","protocol_param":"NULL","obfs":"http_simple"}`

// ProvideClash renders a Clash provider body (the "proxies:" document).
func ProvideClash(list proxy.ProxyList, f QueryFilter) string {
	selected := selectProxies(list, f)

	var b strings.Builder
	b.WriteString("proxies:\n")
	count := 0
	for _, p := range selected {
		line := p.ToClash()
		if line == "" {
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
		count++
	}
	if count == 0 {
		b.WriteString(nullProxy)
		b.WriteString("\n")
	}
	return b.String()
}

// ProvideSurge renders the Surge proxy list. Protocols Surge cannot express
// return an empty line and are skipped.
func ProvideSurge(list proxy.ProxyList, f QueryFilter) string {
	selected := selectProxies(list, f)

	var b strings.Builder
	count := 0
	for _, p := range selected {
		line := p.ToSurge()
		if line == "" {
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
		count++
	}
	if count == 0 {
		b.WriteString("DIRECT = direct\n")
	}
	return b.String()
}
