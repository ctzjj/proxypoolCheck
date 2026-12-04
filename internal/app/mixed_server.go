package app

import (
	"bufio"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"log"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ssrlive/proxypool/pkg/proxy"
	appcache "github.com/ssrlive/proxypoolCheck/internal/cache"
)

func StartMixedProxy(addr string) error {
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	log.Printf("Mixed proxy server listening on %s\n", addr)
	for {
		conn, err := l.Accept()
		if err != nil {
			continue
		}
		go handleMixedConn(conn)
	}
}

func handleMixedConn(conn net.Conn) {
	defer conn.Close()

	br := bufio.NewReader(conn)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	buf, err := br.Peek(1)
	if err != nil {
		return
	}
	conn.SetReadDeadline(time.Time{})

	if buf[0] == 0x05 {
		handleSOCKS5(conn, br)
	} else {
		handleHTTP(conn, br)
	}
}

// dialSelectedProxy dials host:port through the currently selected proxy.
func dialSelectedProxy(host, portStr string) (net.Conn, error) {
	name := GetSelectedProxyName()
	if name == "" {
		return nil, fmt.Errorf("no proxy selected")
	}

	proxies := appcache.GetProxies("proxies")
	var targetProxy proxy.Proxy
	for _, p := range proxies {
		if p.BaseInfo().Name == name {
			targetProxy = p
			break
		}
	}
	if targetProxy == nil {
		return nil, fmt.Errorf("selected proxy %q not found in cache", name)
	}

	o, err := newOutbound(targetProxy)
	if err != nil {
		return nil, fmt.Errorf("convert proxy: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	return o.DialContext(ctx, host, portStr)
}

func dialSelectedOrDirect(host, portStr string) (net.Conn, error) {
	addr := net.JoinHostPort(host, portStr)
	if GetRuleManager().ShouldDirect(addr) {
		return net.DialTimeout("tcp", addr, 10*time.Second)
	}
	return dialSelectedProxy(host, portStr)
}

// --- SOCKS5 ---

func handleSOCKS5(conn net.Conn, br *bufio.Reader) {
	header := make([]byte, 2)
	if _, err := io.ReadFull(br, header); err != nil {
		return
	}
	if header[0] != 0x05 {
		return
	}
	nmethods := int(header[1])
	if nmethods > 0 {
		methods := make([]byte, nmethods)
		if _, err := io.ReadFull(br, methods); err != nil {
			return
		}
	}
	conn.Write([]byte{0x05, 0x00})

	req := make([]byte, 4)
	if _, err := io.ReadFull(br, req); err != nil {
		return
	}
	if req[0] != 0x05 || req[1] != 0x01 {
		return
	}
	atyp := req[3]

	var host string
	switch atyp {
	case 1:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(br, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	case 3:
		lenByte := make([]byte, 1)
		if _, err := io.ReadFull(br, lenByte); err != nil {
			return
		}
		domain := make([]byte, lenByte[0])
		if _, err := io.ReadFull(br, domain); err != nil {
			return
		}
		host = string(domain)
	case 4:
		ip := make([]byte, 16)
		if _, err := io.ReadFull(br, ip); err != nil {
			return
		}
		host = net.IP(ip).String()
	default:
		return
	}

	portBytes := make([]byte, 2)
	if _, err := io.ReadFull(br, portBytes); err != nil {
		return
	}
	port := binary.BigEndian.Uint16(portBytes)
	portStr := strconv.Itoa(int(port))

	target, err := dialSelectedOrDirect(host, portStr)
	if err != nil {
		log.Printf("SOCKS5 dial error: %s\n", err.Error())
		conn.Write([]byte{0x05, 0x04, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})
		return
	}
	defer target.Close()

	conn.Write([]byte{0x05, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00})

	relay(br, conn, target)
}

// --- HTTP CONNECT ---

func handleHTTP(conn net.Conn, br *bufio.Reader) {
	req, err := readHTTPRequest(br)
	if err != nil {
		return
	}
	if strings.HasPrefix(req, "CONNECT ") {
		handleConnect(conn, br, req)
		return
	}
	handleForward(conn, br, req)
}

func handleConnect(conn net.Conn, br *bufio.Reader, req string) {
	parts := strings.Fields(req)
	if len(parts) < 2 {
		return
	}
	targetAddr := parts[1]
	if !strings.Contains(targetAddr, ":") {
		targetAddr = targetAddr + ":80"
	}

	host, portStr, err := net.SplitHostPort(targetAddr)
	if err != nil {
		return
	}

	target, err := dialSelectedOrDirect(host, portStr)
	if err != nil {
		log.Printf("HTTP CONNECT dial error: %s\n", err.Error())
		writeHTTPError(conn, "502 Bad Gateway")
		return
	}
	defer target.Close()

	conn.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n"))
	relay(br, conn, target)
}

// handleForward serves plain HTTP requests. Clients send those in absolute
// form ("GET http://host/path HTTP/1.1") rather than opening a CONNECT
// tunnel, so without this a browser pointed at the mixed port would load
// https pages and fail on every plain http one.
func handleForward(conn net.Conn, br *bufio.Reader, req string) {
	lines := strings.Split(req, "\r\n")
	parts := strings.Fields(lines[0])
	if len(parts) < 3 {
		writeHTTPError(conn, "400 Bad Request")
		return
	}

	u, err := url.Parse(parts[1])
	if err != nil || u.Host == "" || u.Scheme != "http" {
		// CONNECT is the only way to carry https.
		writeHTTPError(conn, "400 Bad Request")
		return
	}

	port := u.Port()
	if port == "" {
		port = "80"
	}
	upstream, err := dialSelectedOrDirect(u.Hostname(), port)
	if err != nil {
		log.Printf("HTTP forward dial error: %s\n", err.Error())
		writeHTTPError(conn, "502 Bad Gateway")
		return
	}
	defer upstream.Close()

	uri := u.RequestURI()
	if uri == "" {
		uri = "/"
	}

	var b strings.Builder
	b.WriteString(parts[0] + " " + uri + " " + parts[2] + "\r\n")

	contentLength := 0
	for _, line := range lines[1:] {
		if line == "" {
			continue
		}
		lower := strings.ToLower(line)
		// hop-by-hop headers must not be forwarded
		if strings.HasPrefix(lower, "proxy-connection:") ||
			strings.HasPrefix(lower, "proxy-authorization:") ||
			strings.HasPrefix(lower, "connection:") ||
			strings.HasPrefix(lower, "keep-alive:") {
			continue
		}
		if strings.HasPrefix(lower, "content-length:") {
			fmt.Sscanf(strings.TrimSpace(line[len("content-length:"):]), "%d", &contentLength)
		}
		b.WriteString(line + "\r\n")
	}
	b.WriteString("Connection: close\r\n\r\n")

	if _, err := upstream.Write([]byte(b.String())); err != nil {
		return
	}
	if contentLength > 0 {
		if _, err := io.CopyN(upstream, br, int64(contentLength)); err != nil {
			return
		}
	}
	relay(br, conn, upstream)
}

func writeHTTPError(conn net.Conn, status string) {
	conn.Write([]byte("HTTP/1.1 " + status + "\r\nContent-Length: 0\r\nConnection: close\r\n\r\n"))
}

func readHTTPRequest(br *bufio.Reader) (string, error) {
	var buf strings.Builder
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return "", err
		}
		buf.WriteString(line)
		if line == "\r\n" || line == "\n" {
			break
		}
	}
	return buf.String(), nil
}

// --- Relay ---

func relay(localReader *bufio.Reader, localWriter net.Conn, remote net.Conn) {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		io.Copy(remote, localReader)
		remote.Close()
		wg.Done()
	}()
	go func() {
		io.Copy(localWriter, remote)
		localWriter.Close()
		wg.Done()
	}()
	wg.Wait()
}

// DialSelectedProxyForTest opens a connection through the selected proxy,
// used by the UI connection test.
func DialSelectedProxyForTest(host, port string) (net.Conn, error) {
	return dialSelectedProxy(host, port)
}
