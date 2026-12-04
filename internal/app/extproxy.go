package app

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"

	"github.com/ssrlive/proxypool/pkg/proxy"
)

// ExtProxy carries a proxy whose protocol proxypool has no native type for,
// such as vless, hysteria2 or anytls.
//
// The original option map is preserved verbatim so the whole pipeline can move
// the node around (dedup, filters, providers) without losing protocol specific
// fields, and the Meta core receives exactly what the source published.
type ExtProxy struct {
	proxy.Base
	opts map[string]any
}

func NewExtProxy(opts map[string]any) *ExtProxy {
	sanitizeMetaOptions(opts)
	e := &ExtProxy{opts: opts}
	e.Base.Name = stringOption(opts, "name")
	e.Base.Server = stringOption(opts, "server")
	e.Base.Type = stringOption(opts, "type")
	e.Base.Port = intOption(opts, "port")
	return e
}

// sanitizeMetaOptions removes options that make the Meta core fail outright.
//
// flow=xtls-rprx-vision only works on a raw TCP connection, but subscriptions
// routinely apply it to ws/grpc nodes as part of a template. The core then
// refuses the connection ("not a valid supported TLS connection"), so the node
// can never pass a health check even when the server itself is fine.
func sanitizeMetaOptions(opts map[string]any) {
	flow, hasFlow := opts["flow"].(string)
	if !hasFlow || flow == "" {
		return
	}
	network, _ := opts["network"].(string)
	if network == "" || network == "tcp" {
		return
	}
	delete(opts, "flow")
}

func stringOption(opts map[string]any, key string) string {
	v, _ := opts[key].(string)
	return v
}

func intOption(opts map[string]any, key string) int {
	switch v := opts[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(v)
		return n
	}
	return 0
}

// CloneOptions returns a copy of the option map so callers cannot mutate the
// proxy behind its back.
func (e *ExtProxy) CloneOptions() map[string]any {
	out := make(map[string]any, len(e.opts))
	for k, v := range e.opts {
		out[k] = v
	}
	return out
}

// optionsForOutput mirrors the current Base fields back into the option map.
//
// The pipeline renames proxies (speed tags, show_remote_speed) and may rewrite
// the server via SetIP; rendering stale values would make the published name
// diverge from the cached one, so subscription entries could not be matched.
func (e *ExtProxy) optionsForOutput() map[string]any {
	opts := e.CloneOptions()
	opts["name"] = e.Base.Name
	opts["server"] = e.Base.Server
	opts["port"] = e.Base.Port
	opts["type"] = e.Base.Type
	return opts
}

func (e *ExtProxy) TypeName() string {
	if e.Base.Type == "" {
		return "unknown"
	}
	return e.Base.Type
}

func (e *ExtProxy) String() string {
	data, err := json.Marshal(e.optionsForOutput())
	if err != nil {
		return ""
	}
	return string(data)
}

func (e *ExtProxy) ToClash() string {
	data, err := json.Marshal(e.optionsForOutput())
	if err != nil {
		return ""
	}
	return "- " + string(data)
}

// ToSurge returns empty: Surge cannot express these protocols, and the provider
// leaves empty entries out.
func (e *ExtProxy) ToSurge() string {
	return ""
}

// Link is unavailable: these protocols are only ever ingested as clash options,
// and a lossy link would silently drop reality/obfs parameters.
func (e *ExtProxy) Link() string {
	return ""
}

func (e *ExtProxy) Identifier() string {
	id := strings.Join([]string{
		e.TypeName(),
		e.Base.Server,
		strconv.Itoa(e.Base.Port),
		stringOption(e.opts, "uuid"),
		stringOption(e.opts, "password"),
		stringOption(e.opts, "auth"),
		stringOption(e.opts, "servername"),
	}, "|")
	return net.JoinHostPort(e.Base.Server, strconv.Itoa(e.Base.Port)) + id
}

func (e *ExtProxy) Clone() proxy.Proxy {
	c := *e
	c.opts = e.CloneOptions()
	return &c
}
