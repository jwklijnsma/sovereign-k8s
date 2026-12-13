// Package egress is a forward proxy that only lets CONNECT tunnels through
// to an allowlist of host names. It is the one way out of an otherwise
// offline cluster for workloads that must reach a few outside services
// (GitHub for the runners), and it logs every decision.
package egress

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Rule is one allowlist entry: an exact host ("github.com") or a suffix
// ("*.actions.githubusercontent.com", which does not match the bare domain).
type Rule struct {
	Host     string
	Wildcard bool
}

// ParseRules reads a comma- or newline-separated allowlist. Entries are
// lower-cased; IP literals are refused (allow names, not addresses).
func ParseRules(s string) ([]Rule, error) {
	var out []Rule
	for _, f := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == ' ' || r == '\t' }) {
		f = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(f), "."))
		if f == "" || strings.HasPrefix(f, "#") {
			continue
		}
		r := Rule{Host: f}
		if strings.HasPrefix(f, "*.") {
			r = Rule{Host: f[2:], Wildcard: true}
		}
		if r.Host == "" || strings.ContainsAny(r.Host, "*/:@") {
			return nil, fmt.Errorf("allowlist entry %q: want host or *.domain", f)
		}
		if _, err := netip.ParseAddr(r.Host); err == nil {
			return nil, fmt.Errorf("allowlist entry %q: IP addresses are not allowed, use a host name", f)
		}
		out = append(out, r)
	}
	if len(out) == 0 {
		return nil, errors.New("empty allowlist")
	}
	return out, nil
}

// Allowed reports whether host (no port) matches a rule.
func Allowed(rules []Rule, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	for _, r := range rules {
		if r.Wildcard {
			if strings.HasSuffix(host, "."+r.Host) {
				return true
			}
		} else if host == r.Host {
			return true
		}
	}
	return false
}

// Proxy is the HTTP handler. CONNECT tunnels (HTTPS) and plain HTTP
// requests are served for allowed hosts on allowed ports (plain HTTP only
// when port 80 is allowed, e.g. for Debian mirrors); everything else gets
// 403.
type Proxy struct {
	Rules []Rule
	Ports map[int]bool
	// Upstream is an optional parent proxy (host:port) for sites where the
	// nodes have no direct route out; tunnels are chained with CONNECT.
	Upstream string
	// AllowPrivate lets allowed names resolve to private, loopback or
	// link-local addresses. Off by default, so a DNS answer can't turn the
	// proxy into a way into the local network.
	AllowPrivate bool
	Resolver     interface {
		LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
	}
	DialTimeout time.Duration
	IdleTimeout time.Duration
	Log         *slog.Logger

	transport *http.Transport
	initOnce  sync.Once

	mu      sync.Mutex
	byHost  map[string]*counts
	open    atomic.Int64
	allowed atomic.Int64
	denied  atomic.Int64
}

type counts struct{ allowed, denied, bytes int64 }

func (p *Proxy) logger() *slog.Logger {
	if p.Log != nil {
		return p.Log
	}
	return slog.Default()
}

func (p *Proxy) count(host string, ok bool, n int64) {
	if ok {
		p.allowed.Add(1)
	} else {
		p.denied.Add(1)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byHost == nil {
		p.byHost = map[string]*counts{}
	}
	if !ok && !Allowed(p.Rules, host) {
		host = "(not allowed)" // keep the metrics small: no label per denied name
	}
	c := p.byHost[host]
	if c == nil {
		c = &counts{}
		p.byHost[host] = c
	}
	if ok {
		c.allowed++
	} else {
		c.denied++
	}
	c.bytes += n
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	log := p.logger().With("client", r.RemoteAddr)
	var host string
	var port int
	if r.Method == http.MethodConnect {
		h, portS, err := net.SplitHostPort(r.Host)
		n, perr := strconv.Atoi(portS)
		if err != nil || perr != nil {
			http.Error(w, "sk8s-egress: CONNECT needs host:port", http.StatusBadRequest)
			return
		}
		host, port = h, n
	} else {
		if r.URL.Scheme != "http" || r.URL.Host == "" {
			http.Error(w, "sk8s-egress: this is a proxy; send absolute http:// URLs or CONNECT", http.StatusBadRequest)
			return
		}
		host, port = r.URL.Hostname(), 80
		if ps := r.URL.Port(); ps != "" {
			n, err := strconv.Atoi(ps)
			if err != nil {
				http.Error(w, "sk8s-egress: bad port", http.StatusBadRequest)
				return
			}
			port = n
		}
	}
	log = log.With("host", host, "port", port, "method", r.Method)
	if reason := p.check(host, port); reason != "" {
		log.Info("denied", "reason", reason)
		p.count(host, false, 0)
		http.Error(w, "sk8s-egress: "+reason, http.StatusForbidden)
		return
	}
	if r.Method != http.MethodConnect {
		p.forward(w, r, host, log)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), p.dialTimeout())
	upstream, err := p.dial(ctx, host, port)
	cancel()
	if err != nil {
		log.Warn("dial failed", "err", err)
		p.count(host, false, 0)
		http.Error(w, "sk8s-egress: "+err.Error(), http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		upstream.Close()
		http.Error(w, "sk8s-egress: hijacking not supported", http.StatusInternalServerError)
		return
	}
	client, buf, err := hj.Hijack()
	if err != nil {
		upstream.Close()
		return
	}
	if _, err := client.Write([]byte("HTTP/1.1 200 Connection established\r\n\r\n")); err != nil {
		client.Close()
		upstream.Close()
		return
	}
	p.open.Add(1)
	start := time.Now()
	n := p.pipe(client, buf, upstream)
	p.open.Add(-1)
	p.count(host, true, n)
	log.Info("tunnel", "bytes", n, "seconds", time.Since(start).Round(time.Millisecond).Seconds())
}

// check returns why host:port is refused, or "" when it is allowed.
func (p *Proxy) check(host string, port int) string {
	if _, err := netip.ParseAddr(host); err == nil {
		return "IP addresses are not allowed"
	}
	if !Allowed(p.Rules, host) {
		return "host not in the allowlist"
	}
	if !p.Ports[port] {
		return "port not allowed"
	}
	return ""
}

// forward serves one plain-HTTP request through a transport that dials
// with the same checks as the tunnels (and never through another proxy
// than the parent).
func (p *Proxy) forward(w http.ResponseWriter, r *http.Request, host string, log *slog.Logger) {
	p.initOnce.Do(func() {
		p.transport = &http.Transport{
			Proxy: nil,
			DialContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
				h, ps, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				n, _ := strconv.Atoi(ps)
				if reason := p.check(h, n); reason != "" {
					return nil, errors.New(reason)
				}
				return p.dial(ctx, h, n)
			},
			MaxIdleConns:          64,
			IdleConnTimeout:       90 * time.Second,
			ResponseHeaderTimeout: 2 * time.Minute,
		}
	})
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range []string{"Proxy-Connection", "Proxy-Authorization", "Connection", "Keep-Alive", "Te", "Trailer", "Upgrade"} {
		out.Header.Del(h)
	}
	resp, err := p.transport.RoundTrip(out)
	if err != nil {
		log.Warn("forward failed", "err", err)
		p.count(host, false, 0)
		http.Error(w, "sk8s-egress: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vs := range resp.Header {
		if k == "Connection" || k == "Keep-Alive" {
			continue
		}
		for _, v := range vs {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	n, _ := io.Copy(w, resp.Body)
	p.count(host, true, n)
	log.Info("http", "status", resp.StatusCode, "bytes", n)
}

func (p *Proxy) dialTimeout() time.Duration {
	if p.DialTimeout > 0 {
		return p.DialTimeout
	}
	return 15 * time.Second
}

// dial opens the TCP connection to host:port, directly (after checking the
// resolved addresses) or through the parent proxy.
func (p *Proxy) dial(ctx context.Context, host string, port int) (net.Conn, error) {
	var d net.Dialer
	target := net.JoinHostPort(host, strconv.Itoa(port))
	if p.Upstream != "" {
		c, err := d.DialContext(ctx, "tcp", p.Upstream)
		if err != nil {
			return nil, fmt.Errorf("parent proxy: %w", err)
		}
		if dl, ok := ctx.Deadline(); ok {
			_ = c.SetDeadline(dl)
		}
		if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
			c.Close()
			return nil, err
		}
		// Read the status line and headers byte by byte so no tunnel data
		// is swallowed by a buffered reader.
		head, err := readHead(c)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("parent proxy: %w", err)
		}
		if !strings.HasPrefix(head, "HTTP/1.1 200") && !strings.HasPrefix(head, "HTTP/1.0 200") {
			c.Close()
			return nil, fmt.Errorf("parent proxy refused: %s", strings.SplitN(head, "\r\n", 2)[0])
		}
		_ = c.SetDeadline(time.Time{})
		return c, nil
	}
	res := p.Resolver
	if res == nil {
		res = net.DefaultResolver
	}
	addrs, err := res.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var lastErr error = fmt.Errorf("%s: no addresses", host)
	for _, a := range addrs {
		a = a.Unmap()
		if !p.AllowPrivate && !Public(a) {
			lastErr = fmt.Errorf("%s resolves to non-public address %s", host, a)
			continue
		}
		c, err := d.DialContext(ctx, "tcp", net.JoinHostPort(a.String(), strconv.Itoa(port)))
		if err == nil {
			return c, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func readHead(r io.Reader) (string, error) {
	var b strings.Builder
	one := make([]byte, 1)
	for b.Len() < 8192 {
		if _, err := io.ReadFull(r, one); err != nil {
			return "", err
		}
		b.WriteByte(one[0])
		if strings.HasSuffix(b.String(), "\r\n\r\n") {
			return b.String(), nil
		}
	}
	return "", errors.New("response header too large")
}

// Public reports whether a is a globally routable unicast address.
func Public(a netip.Addr) bool {
	return a.IsGlobalUnicast() && !a.IsPrivate() && !isShared(a)
}

// 100.64.0.0/10 (carrier-grade NAT) is not "private" in netip but is not
// public either.
func isShared(a netip.Addr) bool {
	return netip.MustParsePrefix("100.64.0.0/10").Contains(a)
}

type idleConn struct {
	net.Conn
	idle time.Duration
}

func (c idleConn) Read(b []byte) (int, error) {
	_ = c.SetReadDeadline(time.Now().Add(c.idle))
	return c.Conn.Read(b)
}

// pipe copies both ways until one side closes or idles out, and returns
// the bytes moved.
func (p *Proxy) pipe(client net.Conn, buf io.Reader, upstream net.Conn) int64 {
	idle := p.IdleTimeout
	if idle <= 0 {
		idle = 10 * time.Minute
	}
	var total atomic.Int64
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		// buf may hold bytes the client sent right after CONNECT.
		n, _ := io.Copy(upstream, io.MultiReader(buf, idleConn{client, idle}))
		total.Add(n)
		closeWrite(upstream)
	}()
	go func() {
		defer wg.Done()
		n, _ := io.Copy(client, idleConn{upstream, idle})
		total.Add(n)
		closeWrite(client)
	}()
	wg.Wait()
	client.Close()
	upstream.Close()
	return total.Load()
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
		return
	}
	_ = c.Close()
}

// WriteMetrics writes Prometheus text metrics.
func (p *Proxy) WriteMetrics(w io.Writer) {
	fmt.Fprintf(w, "# HELP sk8s_egress_open_tunnels Tunnels open now.\n# TYPE sk8s_egress_open_tunnels gauge\nsk8s_egress_open_tunnels %d\n", p.open.Load())
	fmt.Fprintf(w, "# HELP sk8s_egress_requests_total CONNECT requests by result.\n# TYPE sk8s_egress_requests_total counter\n")
	fmt.Fprintf(w, "sk8s_egress_requests_total{result=\"allowed\"} %d\nsk8s_egress_requests_total{result=\"denied\"} %d\n", p.allowed.Load(), p.denied.Load())
	p.mu.Lock()
	defer p.mu.Unlock()
	hosts := make([]string, 0, len(p.byHost))
	for h := range p.byHost {
		hosts = append(hosts, h)
	}
	sort.Strings(hosts)
	fmt.Fprintf(w, "# HELP sk8s_egress_host_requests_total Requests per destination host.\n# TYPE sk8s_egress_host_requests_total counter\n")
	for _, h := range hosts {
		c := p.byHost[h]
		fmt.Fprintf(w, "sk8s_egress_host_requests_total{host=%q,result=\"allowed\"} %d\n", h, c.allowed)
		fmt.Fprintf(w, "sk8s_egress_host_requests_total{host=%q,result=\"denied\"} %d\n", h, c.denied)
	}
	fmt.Fprintf(w, "# HELP sk8s_egress_host_bytes_total Bytes tunnelled per destination host.\n# TYPE sk8s_egress_host_bytes_total counter\n")
	for _, h := range hosts {
		fmt.Fprintf(w, "sk8s_egress_host_bytes_total{host=%q} %d\n", h, p.byHost[h].bytes)
	}
}
