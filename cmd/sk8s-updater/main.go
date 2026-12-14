// sk8s-updater runs cluster updates from inside the cluster: it takes signed
// bundles (console upload or the EU builder), offers them in the console and
// installs one when a cluster-admin clicks Update. See internal/updater.
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/updater"
)

var version = "dev"

func main() {
	var (
		listen    = flag.String("listen", ":8080", "HTTP address (upload API, signed files for the registry VM)")
		data      = flag.String("data", "/data", "persistent volume")
		namespace = flag.String("namespace", "sk8s-system", "namespace of the updater")
		pubKey    = flag.String("builder-key", "/etc/sk8s-updater/sk8s-builder.pub", "trusted builder public key (PEM)")
		registry  = flag.String("registry", os.Getenv("SK8S_REGISTRY"), "cluster registry host:port")
		regCA     = flag.String("registry-ca", "/etc/sk8s-updater/ca.crt", "CA of the cluster registry")
		image     = flag.String("image", os.Getenv("SK8S_UPDATER_IMAGE"), "this pod's image (also used for the node shells)")
		interval  = flag.Duration("interval", 20*time.Second, "how often to look for an asked-for update")
		maxUpload = flag.Int64("max-upload", 40<<30, "largest bundle accepted, in bytes")
		showVer   = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	key, err := os.ReadFile(*pubKey)
	if err != nil {
		log.Error("builder key", "err", err)
		os.Exit(2)
	}
	kc, err := kube.InCluster()
	if err != nil {
		log.Error("Kubernetes client", "err", err)
		os.Exit(2)
	}
	kc.HTTP.Timeout = 5 * time.Minute
	m := kube.NewMapper(kc)

	var regHTTP *http.Client
	if *registry != "" {
		pool := x509.NewCertPool()
		if pem, err := os.ReadFile(*regCA); err == nil {
			pool.AppendCertsFromPEM(pem)
		}
		regHTTP = &http.Client{Timeout: 20 * time.Second, Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool}}}
	}
	u := &updater.Updater{
		M: m, Log: log, Now: time.Now, Namespace: *namespace, Data: *data, PubKey: key, MaxUpload: *maxUpload,
		Runner: &updater.Ansible{M: m, Log: log, Namespace: *namespace, Data: *data, Image: *image,
			Registry: *registry, RegistryHTTP: regHTTP},
	}
	if err := os.MkdirAll(*data, 0o700); err != nil {
		log.Error("data volume", "err", err)
		os.Exit(2)
	}
	u.Load()

	srv := &http.Server{Addr: *listen, Handler: u.Handler(), ReadHeaderTimeout: 30 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http", "err", err)
			os.Exit(1)
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("sk8s-updater started", "version", version, "registry", *registry)
	u.Loop(ctx, *interval)
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
}
