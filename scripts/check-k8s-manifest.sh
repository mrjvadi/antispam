#!/usr/bin/env sh
set -eu

manifest=${1:-k8s/base/deployments.yaml}
[ -f "$manifest" ] || { echo "Kubernetes manifest not found" >&2; exit 2; }

need() {
	if ! grep -Fq "$1" "$manifest"; then
		echo "Kubernetes manifest is missing required marker: $1" >&2
		exit 1
	fi
}

if grep -Eiq 'REPLACE_ME|your_(bot_token|webhook_secret)_here' "$manifest"; then
	echo "Kubernetes manifest contains a credential placeholder" >&2
	exit 1
fi

for marker in \
	'name: gateway' \
	'name: dispatcher' \
	'name: message-analyzer' \
	'name: command-handler' \
	'name: events-manager' \
	'name: nsfw-scanner' \
	'name: nsfw-model' \
	'name: action-worker' \
	'name: nsfw-model' \
	'port: 8001' \
	'NSFW_INFERENCE_URL: "http://nsfw-model' \
	'key: BOT_TOKEN'; do
	need "$marker"
done

echo "Kubernetes deployment smoke check OK"
