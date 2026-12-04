package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"strconv"

	"github.com/metacubex/mihomo/adapter"
	C "github.com/metacubex/mihomo/constant"
	"github.com/ssrlive/proxypool/pkg/proxy"
)

// Outbound is the minimal dialing surface the program needs. Keeping it narrow
// hides which core performs the connection and makes the rest of the code
// independent of the proxy library types.
type Outbound interface {
	Name() string
	DialContext(ctx context.Context, host, port string) (net.Conn, error)
}

type metaOutbound struct {
	p C.Proxy
}

func (m *metaOutbound) Name() string { return m.p.Name() }

func (m *metaOutbound) DialContext(ctx context.Context, host, port string) (net.Conn, error) {
	portNum, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, fmt.Errorf("invalid port %q: %w", port, err)
	}
	meta := &C.Metadata{
		NetWork: C.TCP,
		Host:    host,
		DstPort: uint16(portNum),
	}
	return m.p.DialContext(ctx, meta)
}

// newOutbound turns a pipeline proxy into a dialer backed by the Meta core.
func newOutbound(p proxy.Proxy) (Outbound, error) {
	opts, err := proxyOptions(p)
	if err != nil {
		return nil, err
	}
	cp, err := adapter.ParseProxy(opts)
	if err != nil {
		return nil, fmt.Errorf("parse %s: %w", p.TypeName(), err)
	}
	return &metaOutbound{p: cp}, nil
}

// proxyOptions returns the clash style option map for a proxy.
//
// ExtProxy carries the original source options, which is the only way to keep
// protocol specific fields (reality opts, obfs passwords, ...) intact. Native
// proxypool types only know their own fields, so they are re-serialised.
func proxyOptions(p proxy.Proxy) (map[string]any, error) {
	if ext, ok := p.(*ExtProxy); ok {
		return ext.CloneOptions(), nil
	}

	var opts map[string]any
	if err := json.Unmarshal([]byte(p.String()), &opts); err != nil {
		return nil, err
	}
	normalizeOptions(opts)
	return opts, nil
}

// normalizeOptions converts values that JSON decoded as float64 back into the
// integers the option decoder expects.
func normalizeOptions(opts map[string]any) {
	for _, key := range []string{"port", "alterId", "alter-id", "mtu"} {
		if v, ok := opts[key].(float64); ok {
			opts[key] = int(v)
		}
	}
}
