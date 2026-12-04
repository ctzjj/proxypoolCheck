package app

import (
	"log"
	"strings"
	"time"

	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
)

func retryFailedURLs(failedURLs []string, usableProxies proxy.ProxyList) proxy.ProxyList {
	var newProxies proxy.ProxyList
	maxTries := config.Config.RetryMaxProxies

	for _, urlStr := range failedURLs {
		fetched := false
		// Use a longer timeout for 2-hop retry
		retryTimeout := time.Duration(config.Config.HealthCheckTimeout) * 3 * time.Second
		if retryTimeout < 15*time.Second {
			retryTimeout = 15 * time.Second
		}

		for i, p := range usableProxies {
			if i >= maxTries {
				log.Printf("Retry %s: reached max proxy attempts (%d)\n", urlStr, maxTries)
				break
			}

			o, err := newOutbound(p)
			if err != nil {
				log.Printf("Retry %s: convert proxy error: %s\n", urlStr, err.Error())
				continue
			}

			body, err := httpGetBody(o, urlStr, retryTimeout)
			if err != nil {
				log.Printf("Retry %s via %s failed (%ds timeout): %s\n",
					urlStr, p.BaseInfo().Name, int(retryTimeout.Seconds()), err.Error())
				continue
			}

			log.Printf("Retry %s via %s success\n", urlStr, p.BaseInfo().Name)
			list, err := parseProxiesBody(body)
			if err != nil {
				log.Printf("Retry %s: %s\n", urlStr, err.Error())
				continue
			}
			count := 0
			for _, item := range list {
				pp, ok := usableProxy(item)
				if !ok {
					continue
				}
				if config.Config.ShowRemoteSpeed {
					name := strings.Replace(pp.BaseInfo().Name, " |", "_", 1)
					pp.SetName(name)
				}
				newProxies = append(newProxies, pp)
				count++
			}
			log.Printf("Retry %s: parsed %d proxies via %s\n", urlStr, count, p.BaseInfo().Name)
			fetched = true
			break
		}
		if !fetched {
			log.Printf("Retry %s: all available proxies failed\n", urlStr)
		}
	}
	return newProxies
}
