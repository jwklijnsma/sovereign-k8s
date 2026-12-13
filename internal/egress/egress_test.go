package egress

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestParseRulesAndAllowed(t *testing.T) {
	rules, err := ParseRules("github.com, *.actions.githubusercontent.com\n# comment\nGHCR.io.")
	if err != nil {
		t.Fatal(err)
	}
	for host, want := range map[string]bool{
		"github.com":     true,
		"GitHub.com.":    true,
		"api.github.com": false,
		"pipelines.actions.githubusercontent.com": true,
		"actions.githubusercontent.com":           false, // wildcard is for subdomains only
		"evilactions.githubusercontent.com":       false,
		"ghcr.io":                                 true,
		"github.com.evil.example":                 false,
	} {
		if got := Allowed(rules, host); got != want {
			t.Errorf("Allowed(%q) = %v, want %v", host, got, want)
		}
	}
	for _, bad := range []string{"", "10.0.0.1", "*.", "http://github.com", "github.com:443", "a*.b"} {
		if _, err := ParseRules(bad); err == nil {
			t.Errorf("ParseRules(%q): want error", bad)
		}
	}
}

func TestPublic(t *testing.T) {
	for s, want := range map[string]bool{
		"140.82.121.4": true, "10.0.3.1": false, "192.168.1.5": false, "127.0.0.1": false,
		"169.254.169.254": false, "100.64.1.1": false, "2606:50c0:8000::153": true, "fd00::1": false,
	} {
		if got := Public(netip.MustParseAddr(s)); got != want {
			t.Errorf("Public(%s) = %v, want %v", s, got, want)
		}
	}
}

type fakeResolver map[string][]netip.Addr

func (f fakeResolver) LookupNetIP(_ context.Context, _, host string) ([]netip.Addr, error) {
	if a, ok := f[host]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("no such host %s", host)
}

type tunnel struct {
	net.Conn
	r *bufio.Reader
}

func (t tunnel) Read(b []byte) (int, error) { return t.r.Read(b) }

// connect sends CONNECT host:port to the proxy, reads the response head and
// returns the status line and the tunnel.
func connect(t *testing.T, proxy, target string) (string, tunnel) {
	t.Helper()
	c, err := net.DialTimeout("tcp", proxy, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	br := bufio.NewReader(c)
	status, err := br.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	for {
		line, err := br.ReadString('\n')
		if err != nil || line == "\r\n" {
			break
		}
	}
	return strings.TrimSpace(status), tunnel{c, br}
}

func echoServer(t *testing.T) (int, func()) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(c, c); c.Close() }()
		}
	}()
	return ln.Addr().(*net.TCPAddr).Port, func() { ln.Close() }
}

func TestProxyDecisions(t *testing.T) {
	port, stop := echoServer(t)
	defer stop()
	rules, _ := ParseRules("allowed.test,*.wild.test,private.test")
	loop := []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	p := &Proxy{
		Rules: rules, Ports: map[int]bool{port: true},
		Resolver: fakeResolver{"allowed.test": loop, "x.wild.test": loop, "private.test": loop},
		// The test echo server listens on loopback.
		AllowPrivate: true,
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	ps := strconv.Itoa(port)

	status, c := connect(t, addr, "allowed.test:"+ps)
	if !strings.Contains(status, " 200 ") {
		t.Fatalf("allowed host: %q", status)
	}
	if _, err := c.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "ping" {
		t.Fatalf("tunnel echo: %q %v", buf, err)
	}
	c.Close()

	for target, want := range map[string]string{
		"x.wild.test:" + ps:   " 200 ",
		"other.test:" + ps:    " 403 ",
		"allowed.test:22":     " 403 ",
		"127.0.0.1:" + ps:     " 403 ",
		"wild.test:" + ps:     " 403 ",
		"allowed.test:notnum": " 400 ",
	} {
		status, c := connect(t, addr, target)
		c.Close()
		if !strings.Contains(status, want) {
			t.Errorf("%s: got %q, want %q", target, status, want)
		}
	}

	// Plain HTTP to a port that is not allowed (80 here) is refused.
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(mustURL(srv.URL))}}
	resp, err := cl.Get("http://allowed.test/")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("plain http to port 80: %d, want 403", resp.StatusCode)
	}

	var sb strings.Builder
	p.WriteMetrics(&sb)
	m := sb.String()
	for _, want := range []string{`sk8s_egress_host_requests_total{host="allowed.test",result="allowed"} 1`, `host="(not allowed)"`} {
		if !strings.Contains(m, want) {
			t.Errorf("metrics lack %s:\n%s", want, m)
		}
	}
}

func TestPrivateAddressesBlocked(t *testing.T) {
	port, stop := echoServer(t)
	defer stop()
	rules, _ := ParseRules("rebind.test")
	p := &Proxy{
		Rules: rules, Ports: map[int]bool{port: true},
		Resolver: fakeResolver{"rebind.test": {netip.MustParseAddr("127.0.0.1")}},
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	status, c := connect(t, strings.TrimPrefix(srv.URL, "http://"), "rebind.test:"+strconv.Itoa(port))
	c.Close()
	if !strings.Contains(status, " 502 ") {
		t.Errorf("name resolving to loopback: got %q, want 502", status)
	}
}

func TestUpstreamChaining(t *testing.T) {
	port, stop := echoServer(t)
	defer stop()
	// Parent proxy: allows everything, resolves to loopback.
	rules, _ := ParseRules("allowed.test")
	parent := httptest.NewServer(&Proxy{
		Rules: rules, Ports: map[int]bool{port: true}, AllowPrivate: true,
		Resolver: fakeResolver{"allowed.test": {netip.MustParseAddr("127.0.0.1")}},
	})
	defer parent.Close()
	child := httptest.NewServer(&Proxy{Rules: rules, Ports: map[int]bool{port: true}, Upstream: strings.TrimPrefix(parent.URL, "http://")})
	defer child.Close()

	status, c := connect(t, strings.TrimPrefix(child.URL, "http://"), "allowed.test:"+strconv.Itoa(port))
	defer c.Close()
	if !strings.Contains(status, " 200 ") {
		t.Fatalf("chained: %q", status)
	}
	_, _ = c.Write([]byte("hello"))
	buf := make([]byte, 5)
	if _, err := io.ReadFull(c, buf); err != nil || string(buf) != "hello" {
		t.Fatalf("chained echo: %q %v", buf, err)
	}
}

func mustURL(s string) *url.URL {
	u, err := url.Parse(s)
	if err != nil {
		panic(err)
	}
	return u
}

func TestPlainHTTPForward(t *testing.T) {
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Proxy-Connection") != "" {
			t.Error("hop-by-hop header forwarded")
		}
		fmt.Fprintf(w, "hello from %s", r.Host)
	}))
	defer web.Close()
	port, _ := strconv.Atoi(mustURL(web.URL).Port())
	rules, _ := ParseRules("mirror.test")
	p := &Proxy{
		Rules: rules, Ports: map[int]bool{port: true}, AllowPrivate: true,
		Resolver: fakeResolver{"mirror.test": {netip.MustParseAddr("127.0.0.1")}},
	}
	srv := httptest.NewServer(p)
	defer srv.Close()
	cl := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(mustURL(srv.URL))}}
	for target, want := range map[string]int{
		fmt.Sprintf("http://mirror.test:%d/debian/", port): http.StatusOK,
		fmt.Sprintf("http://other.test:%d/", port):         http.StatusForbidden,
	} {
		resp, err := cl.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%s: %d (%s), want %d", target, resp.StatusCode, body, want)
		}
		if want == http.StatusOK && !strings.Contains(string(body), "hello from mirror.test") {
			t.Errorf("%s: body %q", target, body)
		}
	}
}
