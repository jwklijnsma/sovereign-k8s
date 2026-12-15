// sk8s-autoscaler runs NodePools: Kubernetes workers as Proxmox VE VMs that
// are created when pods can't be scheduled and removed when they sit idle.
package main

import (
	"context"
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

	"github.com/jwklijnsma/sovereign-k8s/internal/autoscaler"
	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/internal/pve"
)

var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func envInt(k string) int {
	n, _ := strconv.Atoi(os.Getenv(k))
	return n
}

func main() {
	var (
		pveURL   = flag.String("pve-url", env("PVE_URL", ""), "Proxmox VE API, e.g. https://192.168.1.10:8006")
		pveToken = flag.String("pve-token-id", env("PVE_TOKEN_ID", ""), "API token id, user@realm!name")
		pveCA    = flag.String("pve-ca-file", env("PVE_CA_FILE", ""), "CA certificate of the Proxmox API, added to the system roots (normally the Proxmox cluster CA)")
		pveInsec = flag.Bool("pve-insecure", env("PVE_INSECURE", "") == "true", "skip TLS verification of the Proxmox API (labs only)")
		endpoint = flag.String("api-endpoint", env("SK8S_API_ENDPOINT", ""), "control plane host:port for kubeadm join (empty = from cluster-info)")
		tplVMID  = flag.Int("template-vmid", envInt("SK8S_TEMPLATE_VMID"), "VM template of the fixed workers (for NodeReplacements)")
		tplNode  = flag.String("template-node", env("SK8S_TEMPLATE_NODE", ""), "Proxmox node that holds the VM template")
		tplStore = flag.String("template-storage", env("SK8S_TEMPLATE_STORAGE", ""), "storage for the disks of a replaced fixed worker")
		tplPool  = flag.String("template-pool", env("SK8S_TEMPLATE_POOL", ""), "Proxmox resource pool of the cluster's machines")
		interval = flag.Duration("interval", 20*time.Second, "reconcile interval")
		listen   = flag.String("listen", ":8080", "address for /metrics and /healthz")
		dryRun   = flag.Bool("dry-run", false, "log what would change, change nothing")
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

	secret := strings.TrimSpace(os.Getenv("PVE_TOKEN_SECRET"))
	if *pveURL == "" || *pveToken == "" || secret == "" {
		log.Error("PVE_URL, PVE_TOKEN_ID and PVE_TOKEN_SECRET are required")
		os.Exit(2)
	}
	if *pveInsec {
		log.Warn("TLS verification of the Proxmox API is OFF (proxmox.api_insecure): labs only")
	}
	tr, err := pve.Transport(*pveCA, *pveInsec)
	if err != nil {
		log.Error("Proxmox TLS", "err", err)
		os.Exit(2)
	}
	cloud := &pve.Client{Base: *pveURL, TokenID: *pveToken, Secret: secret, HTTP: &http.Client{Transport: tr, Timeout: 2 * time.Minute}}
	kc, err := kube.InCluster()
	if err != nil {
		log.Error("Kubernetes client", "err", err)
		os.Exit(2)
	}

	ctl := &autoscaler.Controller{
		Kube: kc, Cloud: cloud, Log: log, APIEndpoint: *endpoint,
		Interval: *interval, DryRun: *dryRun, Metrics: autoscaler.NewMetrics(),
		FixedTemplate: autoscaler.FixedTemplate{Node: *tplNode, VMID: *tplVMID, Storage: *tplStore, Pool: *tplPool},
	}
	mux := http.NewServeMux()
	mux.Handle("/metrics", ctl.Metrics)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) })
	srv := &http.Server{Addr: *listen, Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("http", "err", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	log.Info("sk8s-autoscaler started", "version", version, "proxmox", *pveURL, "dryRun", *dryRun)
	ctl.Run(ctx)
	shut, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = srv.Shutdown(shut)
}
