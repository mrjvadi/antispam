package locale

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// Push distribution over JetStream KV, layered on top of the file-based
// Configure/reload.go mechanism rather than replacing it: services/
// locale-service is the only process that still reads LOCALE_LANG_DIR from
// disk (via Configure) — every other service now gets the merged catalog
// pushed to it over NATS the moment locale-service republishes, instead of
// each of the 11 services independently polling a mounted directory every
// LOCALE_RELOAD_INTERVAL. This also means only locale-service needs the
// ConfigMap/volume mounted at all.
//
// The KV bucket (not a plain pub/sub subject) is deliberate: NATS KV
// Watch delivers the *current* value immediately to a new subscriber
// before switching to live updates, so a service that starts (or
// reconnects) after locale-service last published still gets the current
// catalog right away — it doesn't have to wait for the next edit.

// CatalogKVBucket is the JetStream KV bucket name both locale-service
// (writer) and every other service (via Watch, reader) bind to.
const CatalogKVBucket = "locale-catalog"

// catalogKVKey is the single key the whole catalog is stored under — one
// bucket holding one current snapshot, not one key per language, so a
// subscriber always applies a complete, internally-consistent catalog and
// can never observe fa updated but en still stale mid-publish.
const catalogKVKey = "current"

func bindCatalogBucket(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	return js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:      CatalogKVBucket,
		Description: "shared/locale catalog — single source of truth, published by locale-service",
		History:     1,
	})
}

// PublishCatalog writes the full merged catalog to the shared KV bucket.
// Called only by locale-service; every other service's Watch picks this up
// within about one NATS round trip, not the up-to-15-minute polling delay
// Configure alone would otherwise mean for them.
func PublishCatalog(ctx context.Context, js jetstream.JetStream, catalog map[Lang]map[string]string) error {
	kv, err := bindCatalogBucket(ctx, js)
	if err != nil {
		return fmt.Errorf("locale: bind kv bucket: %w", err)
	}
	raw, err := json.Marshal(catalog)
	if err != nil {
		return fmt.Errorf("locale: marshal catalog: %w", err)
	}
	if _, err := kv.Put(ctx, catalogKVKey, raw); err != nil {
		return fmt.Errorf("locale: kv put: %w", err)
	}
	return nil
}

// Watch subscribes the calling service to locale-service's catalog
// broadcasts for as long as ctx is live. Best-effort and non-blocking: runs
// in its own goroutine, and if NATS/the bucket is unavailable it logs once
// and leaves the embedded baseline in place — a locale problem must never
// block or fail a service's startup. js == nil (e.g. a unit test with no
// real NATS connection) is a silent no-op.
func Watch(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	if js == nil {
		return
	}
	go watchLoop(ctx, js, log)
}

func watchLoop(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	kv, err := bindCatalogBucket(ctx, js)
	if err != nil {
		if log != nil {
			log.Warn("locale: kv bucket unavailable — serving embedded/file catalog only", logger.Error(err))
		}
		return
	}

	watcher, err := kv.Watch(ctx, catalogKVKey)
	if err != nil {
		if log != nil {
			log.Warn("locale: kv watch failed — serving embedded/file catalog only", logger.Error(err))
		}
		return
	}
	defer watcher.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case entry, ok := <-watcher.Updates():
			if !ok {
				return
			}
			// nil marks "every value that existed at watch-start has now
			// been delivered" (per jetstream.KeyWatcher's own contract) —
			// not real data, including on a bucket where the key has never
			// been Put yet. Nothing to apply.
			if entry == nil {
				continue
			}
			if entry.Operation() != jetstream.KeyValuePut {
				// A delete/purge of the key must never blank the catalog
				// out from under every consuming service; ignore it.
				continue
			}
			applyPublishedCatalog(entry.Value(), log)
		}
	}
}

// applyPublishedCatalog layers a received catalog onto the embedded
// baseline — the same "baseline first, override on top" shape reload.go's
// reloadOnce uses for the file path — so a partial/older payload from
// locale-service can never blank out a key the embedded default still has.
func applyPublishedCatalog(raw []byte, log *logger.Logger) {
	var received map[Lang]map[string]string
	if err := json.Unmarshal(raw, &received); err != nil {
		if log != nil {
			log.Warn("locale: received malformed catalog over nats — keeping previous", logger.Error(err))
		}
		return
	}
	merged := freshBaseline()
	mergeInto(merged, received)
	swapCatalog(merged)
	if log != nil {
		log.Info("locale: catalog updated from nats")
	}
}

// EmojiKVBucket is the emoji registry's own bucket — kept separate from
// CatalogKVBucket rather than folded into one payload, because the two
// datasets change independently (an operator adding a new placeholder name
// has nothing to do with a translator editing wording) and this way a
// malformed/partial publish of one can never affect the other.
const EmojiKVBucket = "locale-emoji"

const emojiKVKey = "current"

func bindEmojiBucket(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	return js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:      EmojiKVBucket,
		Description: "shared/locale emoji name->fallback registry — published by locale-service",
		History:     1,
	})
}

// PublishEmojiRegistry is EmojiKVBucket's PublishCatalog equivalent —
// called only by locale-service.
func PublishEmojiRegistry(ctx context.Context, js jetstream.JetStream, registry map[string]EmojiEntry) error {
	kv, err := bindEmojiBucket(ctx, js)
	if err != nil {
		return fmt.Errorf("locale: bind emoji kv bucket: %w", err)
	}
	raw, err := json.Marshal(registry)
	if err != nil {
		return fmt.Errorf("locale: marshal emoji registry: %w", err)
	}
	if _, err := kv.Put(ctx, emojiKVKey, raw); err != nil {
		return fmt.Errorf("locale: emoji kv put: %w", err)
	}
	return nil
}

// WatchEmoji is Watch's equivalent for the emoji registry — every service
// calls both from bootstrap.go.
func WatchEmoji(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	if js == nil {
		return
	}
	go watchEmojiLoop(ctx, js, log)
}

func watchEmojiLoop(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	kv, err := bindEmojiBucket(ctx, js)
	if err != nil {
		if log != nil {
			log.Warn("locale: emoji kv bucket unavailable — serving embedded/file registry only", logger.Error(err))
		}
		return
	}

	watcher, err := kv.Watch(ctx, emojiKVKey)
	if err != nil {
		if log != nil {
			log.Warn("locale: emoji kv watch failed — serving embedded/file registry only", logger.Error(err))
		}
		return
	}
	defer watcher.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case entry, ok := <-watcher.Updates():
			if !ok {
				return
			}
			if entry == nil {
				continue
			}
			if entry.Operation() != jetstream.KeyValuePut {
				continue
			}
			applyPublishedEmojiRegistry(entry.Value(), log)
		}
	}
}

func applyPublishedEmojiRegistry(raw []byte, log *logger.Logger) {
	var received map[string]EmojiEntry
	if err := json.Unmarshal(raw, &received); err != nil {
		if log != nil {
			log.Warn("locale: received malformed emoji registry over nats — keeping previous", logger.Error(err))
		}
		return
	}
	merged := freshEmojiBaseline()
	maps.Copy(merged, received)
	swapEmojiRegistry(merged)
	if log != nil {
		log.Info("locale: emoji registry updated from nats")
	}
}
