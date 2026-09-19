#!/usr/bin/env sh
set -eu

manifest=${1:-k8s/base/deployments.yaml}

if [ ! -f "$manifest" ]; then
  echo "Kubernetes manifest not found" >&2
  exit 2
fi

# Keep output deliberately value-free: this check must never print credential
# contents while running in CI.
if grep -Eiq 'REPLACE_ME|your_(bot_token|webhook_secret)_here|change[-_]?me|changeme' "$manifest"; then
  echo "Kubernetes manifest contains a placeholder credential" >&2
  exit 1
fi

if grep -Eq '^[[:space:]]*kind:[[:space:]]*Secret[[:space:]]*$' "$manifest"; then
  echo "Kubernetes Secret objects must be provisioned outside this repository" >&2
  exit 1
fi

required_keys='TELEGRAM_SECRET_TOKEN BOT_TOKENS'
for key in $required_keys; do
  if ! grep -Eq "secretKeyRef:.*key:[[:space:]]*$key([,}]|$)" "$manifest"; then
    echo "Missing external Secret key reference: $key" >&2
    exit 1
  fi
done

for key in BOT_TOKEN_BOT1 BOT_TOKEN_BOT2 BOT_TOKEN_BOT3 BOT_TOKEN_BOT4 BOT_TOKEN_BOT5 BOT_TOKEN_BOT6 BOT_TOKEN_BOT7 BOT_TOKEN_BOT8 BOT_TOKEN_BOT9 BOT_TOKEN_BOT10; do
  if ! grep -Eq "secretKeyRef:.*key:[[:space:]]*$key([,}]|$)" "$manifest"; then
    echo "Missing gateway Secret key reference: $key" >&2
    exit 1
  fi
done

echo "Kubernetes Secret contract OK"
