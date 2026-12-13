// sk8s-egress is the allowlist proxy for the few workloads of an offline
// cluster that must reach outside services (the GitHub runners). It only
// proxies to host names on its allowlist, on allowed ports (HTTPS tunnels,
// and plain HTTP when port 80 is allowed), and logs every decision.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/egress"
)

var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	var (
		listen   = flag.String("listen", env("EGRESS_LISTEN", ":3128"), "proxy address")
		metrics  = flag.String("metrics-listen", env("EGRESS_METRICS_LISTEN", ":8080"), "address for /metrics and /healthz")
		allow    = flag.String("allow", env("EGRESS_ALLOW", ""), "allowed hosts, comma-separated: host or *.domain")
		allowF   = flag.String("allow-file", env("EGRESS_ALLOW_FILE", ""), "file with allowed hosts, one per line (added to -allow)")
		ports    = flag.String("ports", env("EGRESS_PORTS", "443"), "allowed destination ports, comma-separated")
		upstream = flag.String("upstream", env("EGRESS_UPSTREAM", ""), "parent proxy host:port (empty = connect directly)")
		private  = flag.Bool("allow-private", env("EGRESS_ALLOW_PRIVATE", "") == "true", "let allowed names resolve to private addresses")
		idle     = flag.Duration("idle-timeout", 10*time.Minute, "close a tunnel after this long without traffic")
		logLevel = flag.String("log-level", env("LOG_LEVEL", "info"), "debug, info, warn, error")
		showVer  = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	var lvl slog.Level
	_ = lvl.UnmarshalText([]byte(*logLevel))
	log := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))

	list := *allow
	if *allowF != "" {
		b, err := os.ReadFile(*allowF)
		if err != nil {
			log.Error("allow file", "err", err)
			os.Exit(2)
		}
		list += "\n" + string(b)
	}
	rules, err := egress.ParseRules(list)
	if err != nil {
		log.Error("allowlist", "err", err)
		os.Exit(2)
	}
	portSet := map[int]bool{}
	for _, s := range strings.Split(*ports, ",") {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil || n < 1 || n > 65535 {
			log.Error("bad port", "port", s)
			os.Exit(2)
		}
		portSet[n] = true
	}
	p := &egress.Proxy{Rules: rules, Ports: portSet, Upstream: *upstream, AllowPrivate: *private, IdleTimeout: *idle, Log: log}

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok\n")) })
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4")
		p.WriteMetrics(w)
	})
	ms := &http.Server{Addr: *metrics, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	ps := &http.Server{Addr: *listen, Handler: p, ReadHeaderTimeout: 10 * time.Second}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 2)
	go func() { errc <- ms.ListenAndServe() }()
	go func() { errc <- ps.ListenAndServe() }()
	names := make([]string, 0, len(rules))
	for _, r := range rules {
		if r.Wildcard {
			names = append(names, "*."+r.Host)
		} else {
			names = append(names, r.Host)
		}
	}
	log.Info("sk8s-egress started", "version", version, "listen", *listen, "allow", names, "ports", *ports, "upstream", *upstream)
	select {
	case <-ctx.Done():
	case err := <-errc:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Error("server", "err", err)
			os.Exit(1)
		}
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = ps.Shutdown(sctx)
	_ = ms.Shutdown(sctx)
}
