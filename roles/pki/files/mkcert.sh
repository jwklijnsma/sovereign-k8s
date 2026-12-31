#!/usr/bin/env bash
# mkcert.sh DIR NAME CN SAN...  - an ECDSA certificate signed by DIR/ca.{crt,key}
# SAN entries: DNS:name or IP:address. Creates DIR/NAME.{key,crt}, and makes
# a new key and certificate when the old one expires within 30 days or its key
# is not on P-384 (curves under 384 bits are being phased out).
set -euo pipefail
dir=$1 name=$2 cn=$3; shift 3
if [ -s "$dir/$name.crt" ] && openssl x509 -checkend $((30 * 86400)) -noout -in "$dir/$name.crt" >/dev/null &&
   [[ $(openssl x509 -noout -text -in "$dir/$name.crt") == *'ASN1 OID: secp384r1'* ]]; then
  exit 0
fi
rm -f "$dir/$name.key" "$dir/$name.crt"
umask 077
sans=$(IFS=,; echo "$*")
openssl req -new -nodes -newkey ec -pkeyopt ec_paramgen_curve:P-384 \
  -keyout "$dir/$name.key" -out "$dir/$name.csr" -subj "/CN=$cn" 2>/dev/null
printf 'subjectAltName=%s\nextendedKeyUsage=serverAuth\nkeyUsage=critical,digitalSignature\nbasicConstraints=critical,CA:FALSE\n' "$sans" > "$dir/$name.ext"
openssl x509 -req -in "$dir/$name.csr" -CA "$dir/ca.crt" -CAkey "$dir/ca.key" -CAcreateserial \
  -days 825 -sha384 -extfile "$dir/$name.ext" -out "$dir/$name.crt" 2>/dev/null
rm -f "$dir/$name.csr" "$dir/$name.ext"
echo "created $name"
