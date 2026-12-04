package app

import (
	"log"
	"sync"
	"time"

	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
)

// defaultSpeedTestURL is a small payload endpoint used to measure throughput.
// Cloudflare's speed endpoint is widely reachable and does not require auth.
const defaultSpeedTestURL = "https://speed.cloudflare.com/__down?bytes=10000000"

// SpeedTestProxies measures download throughput for every proxy and stores the
// result in Mbps, which is the unit the /clash/proxies speed filter expects.
func SpeedTestProxies(proxies proxy.ProxyList) {
	if len(proxies) == 0 {
		return
	}

	workers := config.Config.SpeedConnection
	if workers <= 0 {
		workers = 5
	}
	timeout := time.Duration(config.Config.SpeedTimeout) * time.Second
	if timeout <= 0 {
		timeout = 10 * time.Second
	}

	log.Printf("Speed test: %d proxies, %d workers, timeout %v", len(proxies), workers, timeout)

	jobs := make(chan proxy.Proxy)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for p := range jobs {
				o, err := newOutbound(p)
				if err != nil {
					continue
				}
				speed, err := downloadThrough(o, defaultSpeedTestURL, timeout)
				if err != nil || speed <= 0 {
					continue
				}
				ProxyStats.SetSpeed(p.Identifier(), speed)
			}
		}()
	}
	for _, p := range proxies {
		jobs <- p
	}
	close(jobs)
	wg.Wait()

	measured := 0
	for _, p := range proxies {
		if _, ok := ProxyStats.Speed(p.Identifier()); ok {
			measured++
		}
	}
	log.Printf("Speed test done: %d/%d measured", measured, len(proxies))
}
