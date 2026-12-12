#!/usr/bin/env bash
# mkcert.sh DIR NAME CN SAN...  - an ECDSA certificate signed by DIR/ca.{crt,key}
# SAN entries: DNS:name or IP:address. Creates DIR/NAME.{key,crt} once.
set -euo pipefail
dir=$1 name=$2 cn=$3; shift 3
[ -s "$dir/$name.crt" ] && exit 0
umask 077
sans=$(IFS=,; echo "$*")
openssl req -new -nodes -newkey ec -pkeyopt ec_paramgen_curve:P-256 \
  -keyout "$dir/$name.key" -out "$dir/$name.csr" -subj "/CN=$cn" 2>/dev/null
printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\nkeyUsage=critical,digitalSignature\nbasicConstraints=critical,CA:FALSE\n' "$sans" > "$dir/$name.ext"
openssl x509 -req -in "$dir/$name.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAcreateserial \
  -days 825 -sha256 -extfile "$dir/$name.ext" -out "$dir/$name.crt" 2>/dev/null
rm -f "$dir/$name.csr" "$dir/$name.ext"
echo "created $name"
