// Package localesvc is services/locale-service — the single owner of
// LOCALE_LANG_DIR (an operator-editable directory of *.json overrides,
// typically a mounted ConfigMap/volume) AND, since 2026-08-29 ("قوانین
// داخل config"), of config/locale/ too (bind-mounted live the same way,
// see docker-compose.yml — the one deliberate exception to config/'s
// otherwise "baked into the image, read once at startup" contract). It
// watches both directories, and the moment any of its three reserved
// datasets actually changes — the text catalog (LOCALE_LANG_DIR's
// fa.json/en.json/extra/*.json), the emoji registry (config/locale/
// emoji.yaml), or the command-trigger catalog (LOCALE_LANG_DIR's
// commands.json) — publishes it once over its own JetStream KV bucket
// (shared/locale.PublishCatalog, shared/locale.PublishEmojiRegistry,
// shared/commands.PublishTriggers) for every other service's matching
// Watch to pick up — instead of each of the other ~11 services
// independently polling the same directory on its own timer.
//
// This service holds no Telegram state of its own and never calls
// locale.T() or commands.Resolve(): its whole job is "notice a change,
// tell everyone," so it deliberately does not also apply either catalog to
// its own (nonexistent) replies/routing.
package localesvc

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/commands"
	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/locale"
	"github.com/mrjvadi/antispamV2/shared/logger"
)

type Service struct {
	js  jetstream.JetStream
	dir string
	// configLocaleDir is config/locale/ (2026-08-29) — a second watched
	// root, separate from dir (LOCALE_LANG_DIR/settings/), for datasets
	// migrated onto config/'s YAML+schema convention that still need live
	// reload (emoji.yaml today; more as fa/en/commands.json migrate too).
	// Reuses COMMAND_ENGINE_CONFIG_DIR — the same env var command-handler's
	// commandengine.Init/setupprofiles already use for "config" — rather
	// than inventing a second knob for the same root directory.
	configLocaleDir string
	interval        time.Duration
	log             *logger.Logger
}

func New(js jetstream.JetStream, log *logger.Logger) *Service {
	return &Service{
		js:              js,
		dir:             sharedcfg.Env("LOCALE_LANG_DIR", ""),
		configLocaleDir: filepath.Join(sharedcfg.Env("COMMAND_ENGINE_CONFIG_DIR", "config"), "locale"),
		// Matches this feature's original ask: catalog edits on disk should
		// reach every service within about 15 minutes even in the worst
		// case. In practice a change is usually seen within one tick after
		// it lands, and every consumer applies it within a NATS round trip
		// of the publish, not a further poll delay of its own.
		interval: sharedcfg.Duration("LOCALE_RELOAD_INTERVAL", 15*time.Minute),
		log:      log,
	}
}

func (s *Service) Name() string { return "locale-service" }

func (s *Service) Start(ctx context.Context) error {
	// dir (LOCALE_LANG_DIR/settings/) and configLocaleDir (config/locale/)
	// are independent roots now — emoji publishes off the second
	// regardless of whether the first is configured, so an empty dir no
	// longer short-circuits the whole loop the way it used to when emoji
	// still lived alongside fa/en/commands.json in the same directory.
	lastHash := s.publishIfChanged("")
	lastEmojiHash := s.publishEmojiIfChanged("")
	lastTriggersHash := s.publishTriggersIfChanged("")

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.log.Info("locale-service started",
		logger.String("dir", s.dir),
		logger.String("config_locale_dir", s.configLocaleDir),
		logger.Duration("interval", s.interval),
	)

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			lastHash = s.publishIfChanged(lastHash)
			lastEmojiHash = s.publishEmojiIfChanged(lastEmojiHash)
			lastTriggersHash = s.publishTriggersIfChanged(lastTriggersHash)
		}
	}
}

// publishIfChanged rebuilds the catalog from disk, and only calls
// PublishCatalog when the result actually differs from lastHash — this
// keeps a quiet directory from writing a new KV revision (and therefore
// nudging every Watch consumer) every single tick for no reason. Returns
// the hash of what is now published, for the next call to compare against.
func (s *Service) publishIfChanged(lastHash string) string {
	catalog := locale.BuildFromDir(s.dir, s.log)

	// encoding/json sorts map keys, so this hash is stable across runs for
	// identical content regardless of Go's randomized map iteration order —
	// safe to use as a pure change signal, not just within one process.
	raw, err := json.Marshal(catalog)
	if err != nil {
		s.log.Error("locale-service: marshal catalog failed", logger.Error(err))
		return lastHash
	}
	sum := sha256.Sum256(raw)
	hash := string(sum[:])
	if hash == lastHash {
		return lastHash
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := locale.PublishCatalog(ctx, s.js, catalog); err != nil {
		s.log.Error("locale-service: publish catalog failed — will retry next tick", logger.Error(err))
		return lastHash
	}
	s.log.Info("locale-service: catalog published", logger.Int("languages", len(catalog)))
	return hash
}

// publishEmojiIfChanged is publishIfChanged's equivalent for the emoji
// name->fallback registry — same change-detection shape, its own KV
// bucket (shared/locale.EmojiKVBucket) so an emoji-only edit doesn't nudge
// every service's text-catalog watcher for no reason.
func (s *Service) publishEmojiIfChanged(lastHash string) string {
	registry := locale.BuildEmojiFromDir(s.configLocaleDir, s.log)

	raw, err := json.Marshal(registry)
	if err != nil {
		s.log.Error("locale-service: marshal emoji registry failed", logger.Error(err))
		return lastHash
	}
	sum := sha256.Sum256(raw)
	hash := string(sum[:])
	if hash == lastHash {
		return lastHash
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := locale.PublishEmojiRegistry(ctx, s.js, registry); err != nil {
		s.log.Error("locale-service: publish emoji registry failed — will retry next tick", logger.Error(err))
		return lastHash
	}
	s.log.Info("locale-service: emoji registry published", logger.Int("names", len(registry)))
	return hash
}

// publishTriggersIfChanged is publishIfChanged's equivalent for the
// command-trigger catalog (shared/commands) — same change-detection shape,
// its own KV bucket (shared/commands.TriggersKVBucket) so a trigger-word
// edit doesn't nudge every service's text-catalog watcher for no reason.
func (s *Service) publishTriggersIfChanged(lastHash string) string {
	triggers := commands.BuildTriggersFromDir(s.configLocaleDir, s.log)

	raw, err := json.Marshal(triggers)
	if err != nil {
		s.log.Error("locale-service: marshal command triggers failed", logger.Error(err))
		return lastHash
	}
	sum := sha256.Sum256(raw)
	hash := string(sum[:])
	if hash == lastHash {
		return lastHash
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := commands.PublishTriggers(ctx, s.js, triggers); err != nil {
		s.log.Error("locale-service: publish command triggers failed — will retry next tick", logger.Error(err))
		return lastHash
	}
	s.log.Info("locale-service: command triggers published", logger.Int("commands", len(triggers)))
	return hash
}
