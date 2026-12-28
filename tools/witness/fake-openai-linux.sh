#!/bin/sh
# fake-openai.sh for GitHub's throwaway Linux machine: the two names, the certificate and port 443, in this machine only.
set -eu
[ "${GITHUB_ACTIONS:-}" = true ] && [ "$(uname -s)" = Linux ] || { echo refused >&2; exit 1; }
mkdir -p "$1"; cd "$1"
printf '[req]\ndistinguished_name=dn\nx509_extensions=ca\nprompt=no\n[dn]\nCN=Gormlin witness CA\n[ca]\nbasicConstraints=critical,CA:TRUE\nkeyUsage=critical,keyCertSign\nsubjectKeyIdentifier=hash\n' >ca.cnf
openssl req -x509 -newkey rsa:2048 -nodes -days 2 -config ca.cnf -keyout ca.key -out ca.crt
openssl req -newkey rsa:2048 -nodes -subj '/CN=auth.openai.com' -keyout server.key -out server.csr
printf 'subjectAltName=DNS:auth.openai.com,DNS:api.openai.com\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\n' >server.ext
openssl x509 -req -in server.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -extfile server.ext -out server.crt
sudo cp ca.crt /usr/local/share/ca-certificates/gormlin-witness.crt
sudo update-ca-certificates
printf '127.0.0.1 auth.openai.com api.openai.com\n' | sudo tee -a /etc/hosts >/dev/null
sudo sysctl -w net.ipv4.ip_unprivileged_port_start=443