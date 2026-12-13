// sk8s-operator runs the platform the way OpenShift's operators do: it keeps
// the platform components as the installer left them (ClusterOperators,
// ClusterVersion) and installs operators from offline catalogs (OperatorHub:
// CatalogSource, PackageManifest, Subscription, ClusterServiceVersion).
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/operator"
)

var version = "dev"

func main() {
	var (
		interval = flag.Duration("interval", 30*time.Second, "reconcile interval")
		listen   = flag.String("listen", ":8080", "address for /healthz and /readyz")
		platform = flag.Bool("platform", true, "run ClusterOperators and the ClusterVersion")
		olm      = flag.Bool("olm", true, "run the operator lifecycle manager (OperatorHub)")
		logLevel = flag.String("log-level", "info", "debug, info, warn, error")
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

	kc, err := kube.InCluster()
	if err != nil {
		log.Error("Kubernetes client", "err", err)
		os.Exit(2)
	}
	m := kube.NewMapper(kc)
	p := &operator.Platform{M: m, Log: log.With("loop", "platform"), Now: time.Now}
	o := &operator.OLM{M: m, Log: log.With("loop", "olm"), Now: time.Now}

	var lastOK atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		if time.Since(time.Unix(lastOK.Load(), 0)) > 5**interval {
			http.Error(w, "no successful reconcile lately", http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte("ok"))
	})
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("sk8s-operator started", "version", version, "platform", *platform, "olm", *olm)
	t := time.NewTicker(*interval)
	defer t.Stop()
	for {
		ok := true
		if *olm { // operators first: a platform payload may be slow to apply
			if err := o.Reconcile(ctx); err != nil {
				ok = false
				log.Warn("olm", "err", err)
			}
		}
		if *platform {
			if err := p.Reconcile(ctx); err != nil {
				ok = false
				log.Warn("platform", "err", err)
			}
		}
		if ok {
			lastOK.Store(time.Now().Unix())
		}
		select {
		case <-ctx.Done():
			shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = srv.Shutdown(shut)
			return
		case <-t.C:
		}
	}
}
