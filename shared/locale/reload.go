package locale

import (
	"context"
	"maps"
	"os"
	"strings"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// External override layer (opt-in, off by default). The embedded lang/
// files in locale.go are the only thing guaranteed to be present — nothing
// here can ever remove or fully replace that baseline, only extend or
// override individual keys on top of it. A directory that is missing,
// unreadable, or contains a malformed file degrades to "no override" and
// logs, rather than breaking startup or blanking out a language.
//
// Layout of the directory Configure is pointed at (config/locale/ since
// 2026-08-29, "قوانین داخل config" — was settings/ before, same layout,
// just YAML instead of JSON; loadCatalogFS accepts either extension):
//
//	<dir>/fa.yaml, <dir>/en.yaml  — override individual keys of an
//	                                 already-known language (fa/en). Any
//	                                 key not present here still falls back
//	                                 to the embedded default for that key.
//	<dir>/extra/<code>.yaml       — an entirely new language, auto-detected
//	                                 by filename alone: drop e.g.
//	                                 extra/tr.yaml and Settings.Language
//	                                 "tr" starts working immediately, no
//	                                 Go code change, no restart required
//	                                 once the next reload tick runs.
const extraLangSubdir = "extra"

// Configure points the catalog at an external directory: loads it once
// immediately (blocking, so the first request after startup already sees
// any override) and then reloads every interval in the background until
// ctx is cancelled. dir == "" disables the whole layer — T() then serves
// only the embedded baseline, identical to before this feature existed.
//
// interval <= 0 falls back to 15 minutes, matching this feature's original
// ask: catalog edits on disk should show up within about 15 minutes with
// no redeploy. log may be nil (e.g. a call site with no logger handy);
// reload failures are then silently swallowed, same as passing a no-op one.
func Configure(ctx context.Context, dir string, interval time.Duration, log *logger.Logger) {
	if dir == "" {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Minute
	}

	reloadOnce(dir, log)
	reloadEmojiOnce(dir, log)

	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				reloadOnce(dir, log)
				reloadEmojiOnce(dir, log)
			}
		}
	}()
}

// BuildFromDir rebuilds a full catalog from scratch: the embedded baseline,
// then <dir>/*.json overrides, then <dir>/extra/*.json new languages —
// without touching this process's own live T() catalog. Exported for
// services/locale-service, which needs the merged result to publish over
// NATS KV (see shared/locale/kv.go) rather than to apply locally; reloadOnce
// below is the local-apply case, built on top of this same function so the
// merge logic itself only exists once.
//
// Starting from the embedded baseline every call (rather than layering onto
// a previous result) means a key removed on disk is simply absent from the
// next build instead of lingering forever, and a language file deleted from
// extra/ stops being produced at all.
func BuildFromDir(dir string, log *logger.Logger) map[Lang]map[string]string {
	next := freshBaseline()

	if _, err := os.Stat(dir); err != nil {
		// Not configured yet, or a transient mount hiccup — the embedded
		// baseline alone is a perfectly valid result, not an error.
		return next
	}

	if overrides, err := loadCatalogFS(os.DirFS(dir), "."); err == nil {
		mergeInto(next, overrides)
	} else if log != nil {
		log.Warn("locale: reading override dir failed — keeping previous catalog",
			logger.String("dir", dir), logger.Error(err))
	}

	extraDir := dir + "/" + extraLangSubdir
	if _, err := os.Stat(extraDir); err == nil {
		if extra, err := loadCatalogFS(os.DirFS(extraDir), "."); err == nil {
			mergeInto(next, extra)
			if len(extra) > 0 && log != nil {
				names := make([]string, 0, len(extra))
				for code := range extra {
					names = append(names, string(code))
				}
				log.Info("locale: auto-detected extra languages",
					logger.String("dir", extraDir), logger.String("languages", strings.Join(names, ",")))
			}
		} else if log != nil {
			log.Warn("locale: reading extra-language dir failed",
				logger.String("dir", extraDir), logger.Error(err))
		}
	}

	return next
}

// reloadOnce rebuilds and applies the catalog to this process's own live
// T() lookups — the local-apply half of Configure. See BuildFromDir for why
// it rebuilds from the embedded baseline every call rather than mutating
// whatever is already live.
func reloadOnce(dir string, log *logger.Logger) {
	swapCatalog(BuildFromDir(dir, log))
}

// mergeInto layers src on top of dst, per language and per key — an
// override file only needs to contain the keys it actually changes, every
// other key keeps whatever dst already had (ultimately the embedded
// default, unless an earlier layer already overrode it).
func mergeInto(dst, src map[Lang]map[string]string) {
	for lang, msgs := range src {
		if dst[lang] == nil {
			dst[lang] = make(map[string]string, len(msgs))
		}
		maps.Copy(dst[lang], msgs)
	}
}
