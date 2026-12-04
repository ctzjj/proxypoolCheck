package app

import (
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
)

// retryFailedURLs re-fetches sources that failed during the direct crawl, this
// time through healthy proxies.
//
// It only makes sense for failures our own egress caused (blocked, reset,
// timed out). When the destination itself is gone, no proxy can help, so each
// host is probed first and dead ones are skipped instead of burning one attempt
// per proxy. Urls are also retried concurrently: sequentially, nine dead urls
// took minutes and stalled the whole cycle.
func retryFailedURLs(failedURLs []string, usableProxies proxy.ProxyList) proxy.ProxyList {
	var (
		mu        sync.Mutex
		collected proxy.ProxyList
		wg        sync.WaitGroup
	)

	budget := 60 * time.Second
	deadline := time.Now().Add(budget)

	for _, urlStr := range failedURLs {
		u := urlStr
		wg.Add(1)
		go func() {
			defer wg.Done()

			if reason, dead := sourceIsGone(u); dead {
				log.Printf("Retry %s: skipped, destination unreachable directly (%s)\n", u, reason)
				return
			}
			if time.Now().After(deadline) {
				log.Printf("Retry %s: skipped, retry budget exhausted\n", u)
				return
			}

			list, ok := fetchViaProxies(u, usableProxies, deadline)
			if !ok {
				log.Printf("Retry %s: all available proxies failed\n", u)
				return
			}

			mu.Lock()
			collected = append(collected, list...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return collected
}

// sourceIsGone reports whether the host refuses connections outright, which
// means the service is down rather than filtered. A proxy cannot fix that.
func sourceIsGone(rawURL string) (string, bool) {
	host, port, err := targetFromURL(rawURL)
	if err != nil {
		return err.Error(), true
	}

	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, port), 5*time.Second)
	if err == nil {
		conn.Close()
		return "", false
	}

	msg := err.Error()
	switch {
	// Linux says "connection refused", Windows says "actively refused it".
	case strings.Contains(msg, "refused"):
		return msg, true
	case strings.Contains(msg, "no such host"), strings.Contains(msg, "name resolution"):
		return msg, true
	}
	return msg, false
}

func fetchViaProxies(urlStr string, proxies proxy.ProxyList, deadline time.Time) (proxy.ProxyList, bool) {
	maxTries := config.Config.RetryMaxProxies
	// Two hops (ours and the proxy's), so allow more than a direct check but
	// keep it short: a source that needs more than this is not worth 20 tries.
	retryTimeout := time.Duration(config.Config.HealthCheckTimeout) * 2 * time.Second
	if retryTimeout < 10*time.Second {
		retryTimeout = 10 * time.Second
	}

	for i, p := range proxies {
		if i >= maxTries {
			log.Printf("Retry %s: reached max proxy attempts (%d)\n", urlStr, maxTries)
			return nil, false
		}
		if time.Now().After(deadline) {
			return nil, false
		}

		o, err := newOutbound(p)
		if err != nil {
			continue
		}
		body, err := httpGetBody(o, urlStr, retryTimeout)
		if err != nil {
			log.Printf("Retry %s via %s failed: %s\n", urlStr, p.BaseInfo().Name, err.Error())
			continue
		}

		list, err := parseProxiesBody(body)
		if err != nil {
			log.Printf("Retry %s via %s: %s\n", urlStr, p.BaseInfo().Name, err.Error())
			continue
		}

		out := make(proxy.ProxyList, 0, len(list))
		for _, item := range list {
			pp, ok := usableProxy(item)
			if !ok {
				continue
			}
			if config.Config.ShowRemoteSpeed {
				pp.SetName(strings.Replace(pp.BaseInfo().Name, " |", "_", 1))
			}
			out = append(out, pp)
		}
		log.Printf("Retry %s via %s success, parsed %d proxies\n", urlStr, p.BaseInfo().Name, len(out))
		return out, true
	}
	return nil, false
}
