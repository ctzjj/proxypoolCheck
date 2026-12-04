package app

import (
	"fmt"
	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
	"github.com/ssrlive/proxypoolCheck/internal/cache"
	"log"
	"sort"
	"time"
)

var location = time.FixedZone("CST", 8*3600)

// Get all usable proxies from proxypool server and set app vars
func InitApp() error {
	applyMetaLogLevel()

	// Load cached rules and persisted strategy
	GetRuleManager().LoadCache()
	LoadStrategy()
	log.Printf("Route strategy: %s", GetRuleManager().GetStrategy())

	// Phase 1: Direct fetch from all server URLs
	proxies, failedURLs, err := getAllProxies()
	if err != nil {
		log.Println("Get proxies error: ", err)
		cache.LastCrawlTime = fmt.Sprint(time.Now().In(location).Format("2006-01-02 15:04:05"), err)
		return err
	}
	proxies = proxies.Derive().Deduplication()
	updateProxyStats(proxies)
	log.Println("Number of proxies:", cache.AllProxiesCount)

	log.Println("Now proceeding health check...")
	proxies = HealthCheckProxies(proxies)
	log.Println("Phase 1 usable proxy count: ", len(proxies))

	// Phase 2: Retry failed URLs using healthy proxies
	if config.Config.RetryWithProxy && len(failedURLs) > 0 && len(proxies) > 0 {
		log.Printf("Phase 2: retrying %d failed URL(s) with %d usable proxy(ies)\n", len(failedURLs), len(proxies))
		newProxies := retryFailedURLs(failedURLs, proxies)
		if len(newProxies) > 0 {
			log.Printf("Phase 2: got %d new proxies, health checking only new ones\n", len(newProxies))
			newProxies = HealthCheckProxies(newProxies)
			log.Printf("Phase 2: %d new proxies passed health check\n", len(newProxies))
			if len(newProxies) > 0 {
				proxies = append(proxies, newProxies...)
				proxies = proxies.Derive().Deduplication()
				updateProxyStats(proxies)
				log.Println("After merge, total proxies:", cache.AllProxiesCount)
			}
		}
	}

	// Phase 3: Download rule-provider files using usable proxies
	log.Println("Phase 3: downloading rule providers...")
	GetRuleManager().DownloadAndLoad(proxies)
	log.Println("Phase 3: rule providers loaded")

	log.Println("Final usable proxy count: ", len(proxies))

	// Save to cache
	cache.SetProxies("proxies", proxies)
	cache.UsableProxiesCount = len(proxies)

	if config.Config.SpeedTest == true {
		SpeedTestProxies(proxies)
	}

	cache.SetString("clashproxies", ProvideClash(proxies, QueryFilter{}))
	cache.SetString("surgeproxies", ProvideSurge(proxies, QueryFilter{}))

	fmt.Println("Open", config.Config.Domain+":"+config.Config.Port, "to check.")
	return nil
}

// preferredTypeOrder keeps the dashboard stable; anything else follows in
// alphabetical order.
var preferredTypeOrder = []string{
	"ss", "ssr", "vmess", "trojan",
	"vless", "hysteria2", "hysteria", "anytls", "tuic",
	"http", "socks5",
}

func countByType(proxies proxy.ProxyList) []cache.TypeCount {
	counts := make(map[string]int, 8)
	for _, p := range proxies {
		if p == nil {
			continue
		}
		counts[p.TypeName()]++
	}

	out := make([]cache.TypeCount, 0, len(counts))
	seen := make(map[string]bool, len(counts))
	for _, t := range preferredTypeOrder {
		if n, ok := counts[t]; ok {
			out = append(out, cache.TypeCount{Type: t, Count: n})
			seen[t] = true
		}
	}
	rest := make([]string, 0, len(counts))
	for t := range counts {
		if !seen[t] {
			rest = append(rest, t)
		}
	}
	sort.Strings(rest)
	for _, t := range rest {
		out = append(out, cache.TypeCount{Type: t, Count: counts[t]})
	}
	return out
}

func updateProxyStats(proxies proxy.ProxyList) {
	cache.AllProxiesCount = len(proxies)
	cache.SSProxiesCount = proxies.TypeLen("ss")
	cache.SSRProxiesCount = proxies.TypeLen("ssr")
	cache.VmessProxiesCount = proxies.TypeLen("vmess")
	cache.TrojanProxiesCount = proxies.TypeLen("trojan")
	cache.TypeCounts = countByType(proxies)
	cache.LastCrawlTime = fmt.Sprint(time.Now().In(location).Format("2006-01-02 15:04:05"))
}
