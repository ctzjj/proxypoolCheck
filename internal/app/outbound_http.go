package app

import (
	"context"
	"fmt"
	"io"
	"io/ioutil"
	"net"
	"net/http"
	"net/url"
	"time"
)

func targetFromURL(rawURL string) (host, port string, err error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", "", err
	}
	host = u.Hostname()
	port = u.Port()
	if port == "" {
		switch u.Scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		default:
			return "", "", fmt.Errorf("unsupported scheme %q", u.Scheme)
		}
	}
	return host, port, nil
}

// httpClientOver builds a client that sends every request through conn.
func httpClientOver(conn net.Conn, timeout time.Duration) (*http.Client, func()) {
	tr := &http.Transport{
		Dial:                func(string, string) (net.Conn, error) { return conn, nil },
		TLSHandshakeTimeout: timeout,
		DisableKeepAlives:   true,
	}
	client := &http.Client{
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client, tr.CloseIdleConnections
}

// httpGetBody fetches rawURL through the outbound and returns the body.
func httpGetBody(o Outbound, rawURL string, timeout time.Duration) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	host, port, err := targetFromURL(rawURL)
	if err != nil {
		return nil, err
	}
	conn, err := o.DialContext(ctx, host, port)
	if err != nil {
		return nil, fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req = req.WithContext(ctx)

	client, cleanup := httpClientOver(conn, timeout)
	defer cleanup()

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read: %w", err)
	}
	if resp.StatusCode >= 400 {
		return nil, fmt.Errorf("http %d from %s", resp.StatusCode, rawURL)
	}
	return body, nil
}

// downloadThrough measures throughput to a disk-less sink, for speed tests.
func downloadThrough(o Outbound, rawURL string, timeout time.Duration) (float64, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	host, port, err := targetFromURL(rawURL)
	if err != nil {
		return 0, err
	}
	conn, err := o.DialContext(ctx, host, port)
	if err != nil {
		return 0, fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, err
	}
	req = req.WithContext(ctx)

	client, cleanup := httpClientOver(conn, timeout)
	defer cleanup()

	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("request: %w", err)
	}
	defer resp.Body.Close()

	n, err := io.Copy(ioutil.Discard, resp.Body)
	if err != nil {
		return 0, fmt.Errorf("read: %w", err)
	}
	elapsed := time.Since(start).Seconds()
	if elapsed <= 0 || n == 0 {
		return 0, fmt.Errorf("no payload received")
	}
	// Mbps
	return float64(n) * 8 / elapsed / 1000 / 1000, nil
}
