// sk8s-console serves the sovereign-k8s web console.
package main

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jwklijnsma/sovereign-k8s/internal/console"
	"github.com/jwklijnsma/sovereign-k8s/internal/kube"
	"github.com/jwklijnsma/sovereign-k8s/web"
)

var version = "dev"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// sessionKey derives the 32-byte cookie key from SK8S_SESSION_KEY.
func sessionKey() ([]byte, error) {
	k := strings.TrimSpace(os.Getenv("SK8S_SESSION_KEY"))
	if len(k) < 32 {
		return nil, errors.New("SK8S_SESSION_KEY must be set (at least 32 random characters)")
	}
	if raw, err := base64.StdEncoding.DecodeString(k); err == nil && len(raw) == 32 {
		return raw, nil
	}
	sum := sha256.Sum256([]byte(k))
	return sum[:], nil
}

func main() {
	var (
		listen     = flag.String("listen", env("SK8S_LISTEN", ":8443"), "listen address")
		tlsCert    = flag.String("tls-cert", env("SK8S_TLS_CERT", ""), "serve HTTPS with this certificate (empty = plain HTTP behind the ingress)")
		tlsKey     = flag.String("tls-key", env("SK8S_TLS_KEY", ""), "key for --tls-cert")
		cluster    = flag.String("cluster-name", env("SK8S_CLUSTER_NAME", "sovereign-k8s"), "name shown in the masthead")
		publicAPI  = flag.String("public-api-url", env("SK8S_PUBLIC_API_URL", ""), "API URL users give kubectl")
		registry   = flag.String("registry", env("SK8S_REGISTRY", ""), "cluster registry host:port (shown in the UI)")
		appsDomain = flag.String("apps-domain", env("SK8S_APPS_DOMAIN", ""), "wildcard domain for routes, e.g. apps.lab.example")
		namespace  = flag.String("namespace", env("POD_NAMESPACE", "sk8s-console"), "namespace with the project-template ConfigMap")
		updaterURL = flag.String("updater-url", env("SK8S_UPDATER_URL", ""), "in-cluster sk8s-updater for bundle uploads (empty = none)")
		issuer     = flag.String("oidc-issuer", env("SK8S_OIDC_ISSUER", ""), "OIDC issuer URL (empty = token login only)")
		clientID   = flag.String("oidc-client-id", env("SK8S_OIDC_CLIENT_ID", "sk8s-console"), "OIDC client id")
		redirect   = flag.String("oidc-redirect-url", env("SK8S_OIDC_REDIRECT_URL", ""), "https://console.apps.<domain>/auth/callback")
		oidcCA     = flag.String("oidc-ca-file", env("SK8S_OIDC_CA_FILE", ""), "CA of the issuer's certificate")
		tokenLogin = flag.Bool("allow-token-login", env("SK8S_ALLOW_TOKEN_LOGIN", "true") == "true", "allow logging in with a bearer token")
		secContact = flag.String("security-contact", env("SK8S_SECURITY_CONTACT", ""), "security.txt contacts (mailto:, https:// or tel: URIs); empty = no security.txt")
		secExpires = flag.String("security-expires", env("SK8S_SECURITY_EXPIRES", ""), "security.txt expiry, like 2027-12-31T00:00:00Z")
		secPolicy  = flag.String("security-policy", env("SK8S_SECURITY_POLICY", ""), "security.txt policy URL (https://)")
		secURL     = flag.String("security-canonical", env("SK8S_SECURITY_CANONICAL", ""), "public https:// URL of security.txt")
		insecure   = flag.Bool("insecure-cookies", env("SK8S_INSECURE_COOKIES", "") == "true", "send cookies over plain HTTP (local testing only)")
		showVer    = flag.Bool("version", false, "print the version and exit")
	)
	flag.Parse()
	if *showVer {
		fmt.Println(version)
		return
	}
	log := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	die := func(msg string, err error) {
		log.Error(msg, "err", err)
		os.Exit(2)
	}

	key, err := sessionKey()
	if err != nil {
		die("session key", err)
	}
	sealer, err := console.NewSealer(key)
	if err != nil {
		die("session key", err)
	}
	api, err := kube.InCluster()
	if err != nil {
		die("Kubernetes client", err)
	}
	securityTxt, err := console.NewSecurityTxt(*secContact, *secExpires, *secPolicy, *secURL)
	if err != nil {
		die("security.txt", err)
	}
	srv := &console.Server{
		API: api, Sealer: sealer, AllowTokenLogin: *tokenLogin, ClusterName: *cluster,
		PublicAPI: *publicAPI, Registry: *registry, AppsDomain: *appsDomain, Version: version, Secure: !*insecure, Namespace: *namespace, UpdaterURL: *updaterURL,
		Static: web.Static(), Log: log, SecurityTxt: securityTxt,
	}
	if *issuer != "" {
		tr, err := kube.Transport(*oidcCA, false)
		if err != nil {
			die("OIDC CA", err)
		}
		tr.Proxy = http.ProxyFromEnvironment
		secret := strings.TrimSpace(os.Getenv("SK8S_OIDC_CLIENT_SECRET"))
		if secret == "" || *redirect == "" {
			die("OIDC", errors.New("SK8S_OIDC_CLIENT_SECRET and --oidc-redirect-url are required with --oidc-issuer"))
		}
		srv.OIDC = &console.OIDC{Issuer: *issuer, ClientID: *clientID, ClientSecret: secret, RedirectURL: *redirect,
			HTTP: &http.Client{Transport: tr, Timeout: 30 * time.Second}}
	}

	hs := &http.Server{Addr: *listen, Handler: srv.Handler(), ReadHeaderTimeout: 15 * time.Second}
	go func() {
		var err error
		if *tlsCert != "" {
			err = hs.ListenAndServeTLS(*tlsCert, *tlsKey)
		} else {
			err = hs.ListenAndServe()
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			die("listen", err)
		}
	}()
	log.Info("sk8s-console started", "version", version, "listen", *listen, "sso", *issuer != "")
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	shut, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = hs.Shutdown(shut)
}
