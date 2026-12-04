package app

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"errors"
	"github.com/ssrlive/proxypool/pkg/proxy"
	"github.com/ssrlive/proxypoolCheck/config"
	"io/ioutil"
	"log"
	"net/http"
	"strings"
	"time"
)

func getAllProxies() (proxies proxy.ProxyList, failedURLs []string, retErr error) {
	var proxylist proxy.ProxyList

	for _, value := range config.Config.ServerUrl {
		url := formatURL(value)
		body, err := getProxies(url)
		if err != nil {
			log.Printf("Error when fetch %s: %s\n", url, err.Error())
			failedURLs = append(failedURLs, url)
			continue
		}
		list, err := parseProxiesBody(body)
		if err != nil {
			log.Printf("Error when parse %s: %s\n", url, err.Error())
			failedURLs = append(failedURLs, url)
			continue
		}
		log.Printf("Get %s proxy count: %d\n", url, len(list))

		kept := 0
		for _, item := range list {
			pp, ok := usableProxy(item)
			if !ok {
				continue
			}
			if config.Config.ShowRemoteSpeed == true {
				name := strings.Replace(pp.BaseInfo().Name, " |", "_", 1)
				pp.SetName(name)
			}
			proxylist = append(proxylist, pp)
			kept++
		}
		if kept == 0 {
			log.Println("no usable proxy on " + url)
		}
	}

	if proxylist == nil {
		return nil, failedURLs, errors.New("no proxy fetched from any server")
	}
	return proxylist, failedURLs, nil
}

func formatURL(value string) string {
	url := "http://127.0.0.1:8080"
	if value != "http://127.0.0.1:8080" {
		url = value
		if url[len(url)-1] == '/' {
			url = url[:len(url)-1]
		}
	}
	if strings.Contains(url, "/clash/proxies") || looksLikeFile(url) {
		return url
	}
	return url + "/clash/proxies"
}

// fileHosts serve raw files only, so a url on them is never a proxypool server
// root even when it has no extension (e.g. .../Free-servers/main/sub).
var fileHosts = []string{
	"raw.githubusercontent.com",
	"gist.githubusercontent.com",
	"objects.githubusercontent.com",
	"cdn.jsdelivr.net",
	"gitlab.com",
}

// looksLikeFile reports whether the URL already points at a concrete resource
// (a subscription file) instead of a proxypool server root.
func looksLikeFile(rawURL string) bool {
	for _, host := range fileHosts {
		if strings.Contains(rawURL, "//"+host+"/") {
			return true
		}
	}

	path := rawURL
	if i := strings.Index(path, "://"); i >= 0 {
		path = path[i+3:]
	}
	if i := strings.IndexAny(path, "?#"); i >= 0 {
		path = path[:i]
	}
	i := strings.LastIndex(path, "/")
	if i < 0 {
		return false
	}
	last := path[i+1:]
	dot := strings.LastIndex(last, ".")
	if dot <= 0 {
		return false
	}
	switch strings.ToLower(last[dot:]) {
	case ".yaml", ".yml", ".txt", ".json", ".conf", ".base64":
		return true
	}
	return false
}

// get proxy body from url
func getProxies(url string) ([]byte, error) {
	//resp, err := http.Get(url)
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
		},
	}

	client := &http.Client{
		Timeout:   20 * time.Second,
		Transport: tr,
	}
	resp, err := client.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return nil, errors.New("http " + resp.Status + " from " + url)
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return nil, errors.New("empty response from " + url)
	}
	return body, nil
}

// Convert json string(clash format) to proxy
func convert2Proxy(pjson string) (proxy.Proxy, bool) {
	var f interface{}
	err := json.Unmarshal([]byte(pjson), &f)
	if err != nil {
		return nil, false
	}
	jsnMap := f.(interface{}).(map[string]interface{})

	switch jsnMap["type"].(string) {
	case "ss":
		var p proxy.Shadowsocks
		err := json.Unmarshal([]byte(pjson), &p)
		if err != nil {
			return nil, false
		}
		return &p, true
	case "ssr":
		var p proxy.ShadowsocksR
		err := json.Unmarshal([]byte(pjson), &p)
		if err != nil {
			return nil, false
		}
		return &p, true
	case "vmess":
		var p proxy.Vmess
		err := json.Unmarshal([]byte(pjson), &p)
		if err != nil {
			return nil, false
		}
		return &p, true
	case "trojan":
		var p proxy.Trojan
		err := json.Unmarshal([]byte(pjson), &p)
		if err != nil {
			return nil, false
		}
		return &p, true
	}
	return nil, false
}
