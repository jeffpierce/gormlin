#!/bin/sh
# Points this Mac's auth.openai.com and api.openai.com at itself, with a certificate it trusts, so that the
# app under test, and the browser it opens, meet fake-openai.mjs where OpenAI would be. The app has no switch for this
# on purpose. It changes the whole machine: only GitHub's throwaway Macs may run it.
set -eu
[ "${GITHUB_ACTIONS:-}" = true ] && [ "$(uname -s)" = Darwin ] || { echo 'refused: this changes the hosts file and the trusted certificates; only a GitHub Mac runs it' >&2; exit 1; }
dir=$1
mkdir -p "$dir"
cd "$dir"
printf '[req]\ndistinguished_name=dn\nx509_extensions=ca\nprompt=no\n[dn]\nCN=Gormlin witness CA\n[ca]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\nsubjectKeyIdentifier=hash\n' >ca.cnf
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -config ca.cnf -keyout ca.key -out ca.crt
openssl req -newkey rsa:2048 -nodes -subj '/CN=auth.openai.com' -keyout server.key -out server.csr
printf 'subjectAltName=DNS:auth.openai.com,DNS:api.openai.com\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\n' >server.ext
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -extfile server.ext -out server.crt
sudo security add-trusted-cert -d -r trustRoot -k /Library/Keychains/System.keychain ca.crt
printf '127.0.0.1 auth.openai.com api.openai.com\n::1 auth.openai.com api.openai.com\n' | sudo tee -a /etc/hosts >/dev/null
# The app reads the hosts file; Safari goes by the proxy.
networksetup -listallnetworkservices | tail -n +2 | grep -v '^\*' | while read -r service; do
  sudo networksetup -setsecurewebproxy "$service" 127.0.0.1 8443 </dev/null
done