package app

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// directOutbound dials without any proxy, so the probe logic can be tested
// against local httptest servers.
type directOutbound struct{}

func (directOutbound) Name() string { return "direct" }

func (directOutbound) DialContext(ctx context.Context, host, port string) (net.Conn, error) {
	return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(host, port))
}

func TestProbeAccepts204(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	delay, err := probeHTTP(directOutbound{}, srv.URL, 5*time.Second)
	if err != nil {
		t.Fatalf("expected success, got %v", err)
	}
	if delay == 0 {
		t.Fatal("expected a non-zero delay")
	}
}

// A 200 response is what an intercepting proxy or block page returns. It must
// not be mistaken for a working tunnel.
func TestProbeRejects200(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("<html>blocked</html>"))
	}))
	defer srv.Close()

	_, err := probeHTTP(directOutbound{}, srv.URL, 5*time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "unexpected status") {
		t.Fatalf("expected bad status error, got %v", err)
	}
}

func TestProbeRejectsRedirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/blocked", http.StatusFound)
	}))
	defer srv.Close()

	_, err := probeHTTP(directOutbound{}, srv.URL, 5*time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "unexpected status") {
		t.Fatalf("expected bad status error, got %v", err)
	}
}

func TestProbeHonoursTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(3 * time.Second)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	start := time.Now()
	_, err := probeHTTP(directOutbound{}, srv.URL, 300*time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout error")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("probe did not return early, took %v", elapsed)
	}
}

func TestProbeDialError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	rawURL := srv.URL
	srv.Close()

	_, err := probeHTTP(directOutbound{}, rawURL, time.Second)
	if err == nil || !strings.HasPrefix(err.Error(), "dial:") {
		t.Fatalf("expected a dial error, got %v", err)
	}
}

func TestProxyNameIsPanicSafe(t *testing.T) {
	if got := proxyName(nil); got != "?" {
		t.Fatalf("expected the fallback name, got %q", got)
	}
}
