#!/usr/bin/env bash
# roles/registry/files/sk8s-registry-pull.sh against a local HTTPS server
# that plays the in-cluster updater: a correctly signed bundle is imported
# (each image once, with its manifest digest); a bundle whose signature or an
# image's checksum is wrong imports nothing.
set -euo pipefail
# A local test server: never through a proxy.
unset HTTPS_PROXY https_proxy HTTP_PROXY http_proxy ALL_PROXY all_proxy
repo=$(cd "$(dirname "$0")/.." && pwd)
t=$(mktemp -d)
srv=""
trap '[ -n "$srv" ] && kill "$srv" 2>/dev/null; [ -n "${KEEP:-}" ] || rm -rf "${t:?}"' EXIT
mkdir -p "$t/etc" "$t/state" "$t/bin" "$t/www/bundle/files/images"
cd "$t"
# CA, server certificate for updates.apps.test, builder key
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out etc/ca.crt -days 2 -subj /CN=test-ca 2>/dev/null
openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout srv.key -out srv.csr -subj /CN=updates.apps.test 2>/dev/null
printf 'subjectAltName=DNS:updates.apps.test\n' > ext
openssl x509 -req -in srv.csr -CA etc/ca.crt -CAkey ca.key -CAcreateserial -out srv.crt -days 2 -extfile ext 2>/dev/null
openssl ecparam -name secp384r1 -genkey -noout -out builder.key
openssl ec -in builder.key -pubout -out etc/sk8s-builder.pub 2>/dev/null
openssl ecparam -name secp384r1 -genkey -noout -out other.key

port=$((20000 + RANDOM % 20000))
printf 'SK8S_UPDATES_URL=https://updates.apps.test:%s\nSK8S_APPS_VIP=127.0.0.1\n' "$port" > etc/pull.env
cat > serve.py <<'PY'
import http.server, ssl, sys, os
os.chdir(sys.argv[2])
h = http.server.ThreadingHTTPServer(("127.0.0.1", int(sys.argv[1])), http.server.SimpleHTTPRequestHandler)
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain(sys.argv[3], sys.argv[4])
h.socket = c.wrap_socket(h.socket, server_side=True)
h.serve_forever()
PY
python3 serve.py "$port" "$t/www" "$t/srv.crt" "$t/srv.key" 2>/dev/null &
srv=$!

bundle() { # bundle VERSION SIGNING_KEY [TAMPER]
  local f=www/bundle/files
  rm -f "$f"/images/*
  printf 'image-a' > "$f/images/a.tar"; printf 'image-b' > "$f/images/b.tar"
  printf '{"bundle_version":"%s","images":{"a":{"repo":"k8s/a","tag":"1","file":"a.tar","digest":"sha256:%064d"},"b":{"repo":"k8s/b","tag":"2","file":"b.tar","digest":"sha256:%064d"}}}' "$1" 1 2 > "$f/manifest.json"
  (cd "$f" && sha256sum manifest.json images/a.tar images/b.tar > SHA256SUMS)
  openssl dgst -sha384 -sign "$2" -out "$f/SHA256SUMS.sig" "$f/SHA256SUMS"
  [ "${3:-}" = tamper ] && printf 'evil' > "$f/images/b.tar"
  printf '{"version":"%s","images":2}' "$1" > www/bundle/current
}
# systemctl: logs what it is asked; the import instance is "active" only
# when $t/import-active exists (another import running).
cat > bin/systemctl <<EOF
#!/bin/sh
echo "\$*" >> "$t/systemctl"
case "\$1" in is-active) [ -f "$t/import-active" ] && exit 0; exit 3 ;; esac
exit 0
EOF
cat > bin/import <<EOF
#!/bin/sh
echo "\$2:\$3 \$4 \$(cat "\$1")" >> "$t/imported"
EOF
chmod +x bin/systemctl bin/import
run() {
  PATH="$t/bin:$PATH" SK8S_PULL_ETC="$t/etc" SK8S_PULL_STATE="$t/state" SK8S_IMPORT_IMAGE="$t/bin/import" \
    SK8S_IMPORT_URL="" \
    bash "$repo/roles/registry/files/sk8s-registry-pull.sh"
}
for _ in $(seq 50); do curl -fsS --cacert etc/ca.crt --resolve "updates.apps.test:$port:127.0.0.1" -o /dev/null "https://updates.apps.test:$port/" 2>/dev/null && break; sleep 0.1; done

# 1. signed with another key: refused, nothing imported
bundle 2026.12.14-a other.key
if run > log 2>&1; then echo "FAIL: foreign signature accepted"; cat log; exit 1; fi
if ! grep -q "does not verify" log || [ -f imported ]; then echo "FAIL: foreign signature"; cat log; exit 1; fi
echo "ok: refuses a bundle signed by another key"

# 2. an image that does not match the signed checksum: refused before import
bundle 2026.12.14-b builder.key tamper
if run > log 2>&1; then echo "FAIL: tampered image accepted"; exit 1; fi
if ! grep -q "images/b.tar does not match" log || grep -q "k8s/b" imported 2>/dev/null; then echo "FAIL: tampered image"; cat log; exit 1; fi
echo "ok: refuses an image that does not match the signed checksums"
rm -f imported

# 3. a good bundle: both images imported with their manifest digests, once
bundle 2026.12.14-c builder.key
run > log 2>&1 || { echo "FAIL: good bundle"; cat log; exit 1; }
if ! grep -q "^k8s/a:1 sha256:0*1 image-a$" imported || ! grep -q "^k8s/b:2 sha256:0*2 image-b$" imported; then
  echo "FAIL: imports"; cat imported; exit 1
fi
run > log 2>&1
[ "$(wc -l < imported)" = 2 ] || { echo "FAIL: imported twice"; exit 1; }
[ "$(cat state/imported)" = 2026.12.14-c ] || { echo "FAIL: state"; exit 1; }
echo "ok: imports a signed bundle once"

# 4. while another import runs (the installer), it waits and stops nothing
bundle 2026.12.14-d builder.key
touch import-active; : > systemctl
run > log 2>&1 || { echo "FAIL: busy import"; cat log; exit 1; }
if grep -q "stop" systemctl || [ "$(cat state/imported)" != 2026.12.14-c ]; then
  echo "FAIL: touched the running import"; cat systemctl; exit 1
fi
rm import-active
echo "ok: leaves another running import alone"
echo "registry pull: all checks passed"
