#!/usr/bin/env sh
set -eu

checker=${1:-scripts/check-k8s-secrets.sh}
tmpdir=$(mktemp -d "${TMPDIR:-/tmp}/antispam-k8s-secrets.XXXXXX")
trap 'rm -rf "$tmpdir"' EXIT HUP INT TERM

cp k8s/base/deployments.yaml "$tmpdir/valid.yaml"
"$checker" "$tmpdir/valid.yaml" >/dev/null

sed '0,/TELEGRAM_SECRET_TOKEN/s//REPLACE_ME/' k8s/base/deployments.yaml > "$tmpdir/invalid.yaml"
if "$checker" "$tmpdir/invalid.yaml" >/dev/null 2>&1; then
  echo "placeholder fixture unexpectedly passed" >&2
  exit 1
fi

echo "Kubernetes Secret contract tests passed"
