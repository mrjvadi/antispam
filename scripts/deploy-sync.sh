#!/usr/bin/env bash
set -euo pipefail

# deploy-sync.sh — the ONLY sanctioned way to push local repo changes to
# the production server. Built 2026-08-31 after a real incident: a blind
# `tar czf . .` sync (excluding only .git) swept up a stale local .env and
# overwrote the server's real production secrets (Mongo/Redis/bot tokens),
# taking the whole fleet down. Every safeguard below exists specifically
# to make that exact class of mistake structurally impossible, not just
# "be more careful next time":
#
#   1. Secrets/env files are excluded at the SOURCE, before anything is
#      even packed — they never leave this machine as part of a sync.
#   2. The remote .env is excluded AGAIN on extraction, as defense in
#      depth, in case exclude #1 is ever bypassed (e.g. a future caller
#      forgets to use this script and tars by hand).
#   3. The remote .env is backed up, timestamped, before every single
#      sync — even one that should never touch it — so there is always a
#      same-minute restore point no matter what goes wrong.
#   4. After extraction, every credential-shaped key this project depends
#      on is checked for actually being non-empty on the server, and the
#      script FAILS LOUDLY if any of them look wiped, rather than silently
#      deploying atop a broken .env the way the original incident did.
#
# Usage: bash scripts/deploy-sync.sh
# (SSH target is read from the same wrapper this project's own sessions
# already use — see project memory "SSH access to server" if this needs
# to change.)

SERVER_SSH_WRAPPER="${DEPLOY_SSH_WRAPPER:-$HOME/.claude-ssh-tools/ssh_65109.sh}"
REMOTE_DIR="${DEPLOY_REMOTE_DIR:-/opt/antispam}"
LOCAL_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"

ssh_run() { bash "$SERVER_SSH_WRAPPER" "$1"; }

# Never let any of these leave this machine, no matter how the tar's own
# top-level scope is specified by whoever runs this script.
EXCLUDES=(
	--exclude='.git'
	--exclude='node_modules'
	--exclude='.env'
	--exclude='.env.*'
	--exclude='*.pem'
	--exclude='*.key'
	--exclude='id_rsa*'
	--exclude='*.session'
	# Local build artifacts (from ad-hoc `go build ./...` runs during
	# development) — pure dead weight in a sync: the server always builds
	# its own binaries via Docker (see docker-compose build), it never
	# runs one pushed from here. Found live 2026-08-31: these alone made
	# every sync ~170MB and took several minutes over a slow link, for
	# zero benefit — the actual source diff was a few KB.
	--exclude='bin'
	--exclude='antispamV2'
	--exclude='*.test'
)

# Keys this project cannot run without — if any comes back empty/missing
# on the server after a sync, something is badly wrong and the deploy
# must not be treated as successful.
REQUIRED_ENV_KEYS=(MONGO_USER MONGO_PASSWORD REDIS_PASSWORD BOT_TOKEN)

TMPTAR="$(mktemp /tmp/deploy-sync-XXXXXX.tar.gz)"
trap 'rm -f "$TMPTAR"' EXIT

echo "==> Packing $LOCAL_DIR (secrets excluded) into $TMPTAR"
tar czf "$TMPTAR" "${EXCLUDES[@]}" -C "$LOCAL_DIR" .

echo "==> Backing up remote .env (timestamped, before touching anything)"
ssh_run "test -f $REMOTE_DIR/.env && cp $REMOTE_DIR/.env $REMOTE_DIR/.env.bak-\$(date +%Y%m%d-%H%M%S) || true"

echo "==> Transferring"
cat "$TMPTAR" | bash "$SERVER_SSH_WRAPPER" "cat > /tmp/deploy-sync.tar.gz"

echo "==> Extracting on server (still excluding .env — defense in depth)"
ssh_run "cd $REMOTE_DIR && tar xzf /tmp/deploy-sync.tar.gz --exclude='.env' --exclude='.env.*' && rm -f /tmp/deploy-sync.tar.gz"

echo "==> Verifying required .env keys survived, non-empty"
FAILED=0
for key in "${REQUIRED_ENV_KEYS[@]}"; do
	if ! ssh_run "grep -qE '^${key}=.+' $REMOTE_DIR/.env"; then
		echo "    !! ${key} is missing or empty in the server's .env"
		FAILED=1
	fi
done

if [ "$FAILED" -ne 0 ]; then
	echo "==> ABORTING: one or more required .env keys look wiped."
	echo "    The most recent backup is $REMOTE_DIR/.env.bak-<timestamp> (just taken above)."
	echo "    Restore the affected keys from that backup before deploying anything on top of this."
	exit 1
fi

echo "==> Sync OK. .env untouched and verified; a fresh backup exists on the server."
