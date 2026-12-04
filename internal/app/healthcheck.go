package app

import (
	"context"
	"fmt"
	"io"
	"io/ioutil"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	C "github.com/Dreamacro/clash/constant"
	"github.com/ssrlive/proxypool/pkg/healthcheck"
	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
)

// proxy health checking.
//
// The upstream healthcheck.HTTPHeadViaProxy accepts any response with a
// status below 400, which lets captive portals and HTTP-injected block pages
// (common on mainland networks) mark dead proxies as alive. It also gives
// every proxy a single attempt, so slow cold starts are discarded.
//
// The checker below requires the exact expected status (204), retries, and
// confirms survivors through HTTPS so that only tunnels which really work for
// TLS traffic make it into the pool.

const (
	defaultCheckURL        = "http://www.gstatic.com/generate_204"
	defaultConfirmCheckURL = "https://www.gstatic.com/generate_204"
)

func probeURLMetadata(rawURL string) (C.Metadata, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return C.Metadata{}, err
	}
	port := u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		default:
			return C.Metadata{}, fmt.Errorf("unsupported scheme %q", u.Scheme)
		}
	}
	return C.Metadata{
		NetWork:  C.TCP,
		AddrType: C.AtypDomainName,
		Host:     u.Hostname(),
		DstPort:  port,
	}, nil
}

// probeProxy dials rawURL through cp and reports the round-trip delay.
// A proxy is only considered alive when the request succeeds and returns
// exactly http.StatusNoContent, the documented answer of generate_204.
//
// Some clash adapters do not honour context cancellation, so the probe also
// runs under a hard wall-clock deadline; otherwise one stuck dial would block
// a worker slot forever.
func probeProxy(cp C.Proxy, rawURL string, timeout time.Duration) (uint16, error) {
	type result struct {
		delay uint16
		err   error
	}
	ch := make(chan result, 1)
	go func() {
		delay, err := probeHTTP(cp, rawURL, timeout)
		ch <- result{delay, err}
	}()

	hard := timeout + 3*time.Second
	select {
	case r := <-ch:
		return r.delay, r.err
	case <-time.After(hard):
		return 0, fmt.Errorf("request: hard timeout after %v", hard)
	}
}

func probeHTTP(cp C.Proxy, rawURL string, timeout time.Duration) (uint16, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	addr, err := probeURLMetadata(rawURL)
	if err != nil {
		return 0, err
	}
	conn, err := cp.DialContext(ctx, &addr)
	if err != nil {
		return 0, fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req = req.WithContext(ctx)

	tr := &http.Transport{
		Dial:                func(string, string) (net.Conn, error) { return conn, nil },
		TLSHandshakeTimeout: timeout,
		DisableKeepAlives:   true,
	}
	defer tr.CloseIdleConnections()

	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	_, _ = io.Copy(ioutil.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()

	if resp.StatusCode != http.StatusNoContent {
		return 0, fmt.Errorf("unexpected status %d", resp.StatusCode)
	}

	delay := uint16(time.Since(start) / time.Millisecond)
	if delay == 0 {
		delay = 1
	}
	return delay, nil
}

type checkStats struct {
	dialErr    int
	httpErr    int
	statusErr  int
	convertErr int
	samples    []string
}

func (cs *checkStats) record(err error, name string) {
	msg := err.Error()
	switch {
	case strings.HasPrefix(msg, "dial:"):
		cs.dialErr++
	case strings.HasPrefix(msg, "unexpected status"):
		cs.statusErr++
	case strings.HasPrefix(msg, "convert:"), strings.HasPrefix(msg, "parse:"):
		cs.convertErr++
	default:
		cs.httpErr++
	}
	if len(cs.samples) < 5 {
		cs.samples = append(cs.samples, fmt.Sprintf("%s: %s", name, msg))
	}
}

func (cs *checkStats) String() string {
	s := fmt.Sprintf("dial errors %d, http errors %d, bad status %d, convert errors %d",
		cs.dialErr, cs.httpErr, cs.statusErr, cs.convertErr)
	if len(cs.samples) > 0 {
		s += "; e.g. " + strings.Join(cs.samples, " | ")
	}
	return s
}

// proxyName is panic-safe: some hand-written proxy implementations expose
// incomplete BaseInfo values.
func proxyName(p proxy.Proxy) (name string) {
	defer func() {
		if recover() != nil {
			name = "?"
		}
	}()
	return p.BaseInfo().Name
}

type probeOutcome struct {
	p     proxy.Proxy
	delay uint16
	err   error
}

func probeOne(p proxy.Proxy, rawURL string, timeout time.Duration, attempts int) (o probeOutcome) {
	o.p = p
	defer func() {
		if r := recover(); r != nil {
			o.err = fmt.Errorf("convert: panic %v", r)
		}
	}()

	cp, err := proxyToClash(p)
	if err != nil {
		o.err = fmt.Errorf("convert: %w", err)
		return
	}
	for a := 0; a < attempts; a++ {
		delay, err := probeProxy(cp, rawURL, timeout)
		if err == nil {
			o.delay, o.err = delay, nil
			return
		}
		o.err = err
	}
	return
}

// checkPool probes every proxy against rawURL and returns the survivors.
// All result aggregation happens on the calling goroutine so the proxy
// statistics stay single-writer and no lock can be held across a panic.
func checkPool(proxies proxy.ProxyList, rawURL string, workers int, timeout time.Duration, attempts int) proxy.ProxyList {
	if workers < 1 {
		workers = 1
	}
	if attempts < 1 {
		attempts = 1
	}

	jobs := make(chan proxy.Proxy)
	out := make(chan probeOutcome, workers)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				out <- probeOne(p, rawURL, timeout, attempts)
			}
		}()
	}
	go func() {
		for _, p := range proxies {
			jobs <- p
		}
		close(jobs)
	}()
	go func() {
		wg.Wait()
		close(out)
	}()

	passed := make(proxy.ProxyList, 0, len(proxies))
	var stats checkStats
	for r := range out {
		if r.err == nil {
			passed = append(passed, r.p)
			if ps, ok := healthcheck.ProxyStats.Find(r.p); ok {
				ps.UpdatePSDelay(r.delay)
			} else {
				healthcheck.ProxyStats = append(healthcheck.ProxyStats, healthcheck.Stat{
					Id:    r.p.Identifier(),
					Delay: r.delay,
				})
			}
			continue
		}
		stats.record(r.err, proxyName(r.p))
	}

	log.Printf("  probe %s: %d/%d survived; %s", rawURL, len(passed), len(proxies), stats.String())
	return passed
}

// HealthCheckProxies runs the two-stage check over the given proxies.
//
// Stage 1 rejects everything that cannot return a genuine 204 over plain HTTP.
// Stage 2 re-probes the survivors over HTTPS, which is what real clients use,
// and drops anything that only relays plain HTTP or returns injected content.
func HealthCheckProxies(proxies proxy.ProxyList) proxy.ProxyList {
	if len(proxies) == 0 {
		return proxies
	}

	workers := config.Config.HealthCheckConnection
	timeout := time.Duration(config.Config.HealthCheckTimeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	attempts := config.Config.HealthCheckAttempts
	primaryURL := config.Config.HealthCheckURL
	confirmURL := config.Config.HealthCheckConfirmURL

	log.Printf("Health check stage 1: %d proxies, %d workers, %v timeout, %d attempt(s), target %s",
		len(proxies), workers, timeout, attempts, primaryURL)

	stage1 := checkPool(proxies, primaryURL, workers, timeout, attempts)
	log.Printf("Health check stage 1: %d/%d usable", len(stage1), len(proxies))

	if len(stage1) == 0 {
		return stage1
	}
	if confirmURL == "" || confirmURL == "off" || confirmURL == "none" {
		return stage1
	}

	confirmTimeout := timeout + 5*time.Second
	log.Printf("Health check stage 2: confirming %d proxies over %s", len(stage1), confirmURL)
	stage2 := checkPool(stage1, confirmURL, workers, confirmTimeout, attempts)
	log.Printf("Health check stage 2: %d/%d usable", len(stage2), len(stage1))
	return stage2
}
