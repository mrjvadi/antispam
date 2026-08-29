// Package localesvc is services/locale-service — the single owner of
// config/locale/ (2026-08-29: fully migrated here from settings/,
// "قوانین داخل config" — see this repo's own settings/README.md history
// via git log for the pre-migration shape). Unlike every other service,
// this one gets config/ live-bind-mounted (see docker-compose.yml) rather
// than baked into its image and read once at startup — the deliberate
// exception that lets these 4 reserved datasets — the text catalog
// (fa.yaml/en.yaml/extra/*.yaml), the emoji registry (emoji.yaml), and
// the command-trigger catalog (commands.yaml) — keep updating within
// about a second of an edit, no rebuild/redeploy, exactly like they did
// back when this all lived under settings/. It watches that one
// directory, and the moment any of the three actually changes, publishes
// it once over its own JetStream KV bucket (shared/locale.PublishCatalog,
// shared/locale.PublishEmojiRegistry, shared/commands.PublishTriggers)
// for every other service's matching Watch to pick up — instead of each
// of the other ~11 services independently polling the same directory on
// its own timer.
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
	js jetstream.JetStream
	// dir is config/locale/ — reuses COMMAND_ENGINE_CONFIG_DIR, the same
	// env var command-handler's commandengine.Init/setupprofiles already
	// use for "config", rather than inventing a second knob for the same
	// root directory.
	dir      string
	interval time.Duration
	log      *logger.Logger
}

func New(js jetstream.JetStream, log *logger.Logger) *Service {
	return &Service{
		js:  js,
		dir: filepath.Join(sharedcfg.Env("COMMAND_ENGINE_CONFIG_DIR", "config"), "locale"),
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
	lastHash := s.publishIfChanged("")
	lastEmojiHash := s.publishEmojiIfChanged("")
	lastTriggersHash := s.publishTriggersIfChanged("")

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	s.log.Info("locale-service started",
		logger.String("dir", s.dir),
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
	registry := locale.BuildEmojiFromDir(s.dir, s.log)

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
	triggers := commands.BuildTriggersFromDir(s.dir, s.log)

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
