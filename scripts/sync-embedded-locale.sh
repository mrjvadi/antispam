#!/usr/bin/env sh
# config/locale/*.yaml (fa.yaml, en.yaml, emoji.yaml, enums.yaml,
# commands.yaml) is the one place these get hand-edited (2026-08-29,
# explicit user request "قوانین داخل config" — fully migrated off the old
# settings/ + LOCALE_LANG_DIR mechanism; see git log for that history).
#
# shared/locale/lang/*.json, shared/commands/triggers.json, and
# shared/enumwords/enums.json are NOT a second source of truth: they only
# exist because Go's //go:embed directive cannot reach outside its own
# package directory (no "../../config/..." pattern is allowed), so a
# mirror copy has to physically live next to the Go source that embeds
# it — and stays JSON there, since nothing about the embedded-baseline
# format needed to change, only the hand-edited source's location and
# format did. This script is that mirror step — run it after editing
# anything under config/locale/, before committing or building.
#
# settings_sync_test.go (repo root) fails loudly if any of these drift,
# so a forgotten sync is caught at `go test` time, not silently shipped.
set -eu
cd "$(dirname "$0")/.."

python3 -c '
import json, yaml

def convert(src, dst):
    with open(src, encoding="utf-8") as f:
        doc = yaml.safe_load(f)
    with open(dst, "w", encoding="utf-8") as f:
        json.dump(doc, f, ensure_ascii=False, indent=2, sort_keys=True)
        f.write("\n")

convert("config/locale/fa.yaml", "shared/locale/lang/fa.json")
convert("config/locale/en.yaml", "shared/locale/lang/en.json")
convert("config/locale/emoji.yaml", "shared/locale/lang/emoji.json")
convert("config/locale/enums.yaml", "shared/enumwords/enums.json")
convert("config/locale/commands.yaml", "shared/commands/triggers.json")
'

echo "synced: config/locale/fa.yaml -> shared/locale/lang/fa.json"
echo "synced: config/locale/en.yaml -> shared/locale/lang/en.json"
echo "synced: config/locale/emoji.yaml -> shared/locale/lang/emoji.json"
echo "synced: config/locale/enums.yaml -> shared/enumwords/enums.json"
echo "synced: config/locale/commands.yaml -> shared/commands/triggers.json"
