package commands

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nats-io/nats.go/jetstream"

	"github.com/mrjvadi/antispamV2/shared/logger"
)

// Push distribution over JetStream KV, same shape and same reasoning as
// shared/locale/kv.go: services/locale-service is the only process that
// reads LOCALE_LANG_DIR/commands.json from disk (via Configure); every
// other service gets the merged trigger catalog pushed to it the moment
// locale-service republishes.
//
// A separate bucket from locale's own (not a shared payload) because the
// two datasets change independently — a translator editing wording has
// nothing to do with an operator adding a command's trigger word — so a
// malformed/partial publish of one can never affect the other.

// TriggersKVBucket is the JetStream KV bucket both locale-service (writer)
// and every other service (via Watch, reader) bind to.
const TriggersKVBucket = "command-triggers"

const triggersKVKey = "current"

func bindTriggersBucket(ctx context.Context, js jetstream.JetStream) (jetstream.KeyValue, error) {
	return js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{
		Bucket:      TriggersKVBucket,
		Description: "shared/commands trigger catalog — single source of truth, published by locale-service",
		History:     1,
	})
}

// PublishTriggers writes the full merged trigger catalog to the shared KV
// bucket. Called only by locale-service.
func PublishTriggers(ctx context.Context, js jetstream.JetStream, triggers map[string]map[string][]string) error {
	kv, err := bindTriggersBucket(ctx, js)
	if err != nil {
		return fmt.Errorf("commands: bind kv bucket: %w", err)
	}
	raw, err := json.Marshal(triggers)
	if err != nil {
		return fmt.Errorf("commands: marshal triggers: %w", err)
	}
	if _, err := kv.Put(ctx, triggersKVKey, raw); err != nil {
		return fmt.Errorf("commands: kv put: %w", err)
	}
	return nil
}

// Watch subscribes the calling service to locale-service's trigger-catalog
// broadcasts for as long as ctx is live. Best-effort and non-blocking: a
// command-routing problem must never block or fail a service's startup.
// js == nil is a silent no-op.
func Watch(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	if js == nil {
		return
	}
	go watchLoop(ctx, js, log)
}

func watchLoop(ctx context.Context, js jetstream.JetStream, log *logger.Logger) {
	kv, err := bindTriggersBucket(ctx, js)
	if err != nil {
		if log != nil {
			log.Warn("commands: kv bucket unavailable — serving embedded/file triggers only", logger.Error(err))
		}
		return
	}

	watcher, err := kv.Watch(ctx, triggersKVKey)
	if err != nil {
		if log != nil {
			log.Warn("commands: kv watch failed — serving embedded/file triggers only", logger.Error(err))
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
			applyPublishedTriggers(entry.Value(), log)
		}
	}
}

// applyPublishedTriggers layers a received catalog onto the embedded
// baseline — same "baseline first, override on top" shape reload.go uses
// for the file path — so a partial/older payload can never blank out a
// command's default trigger words.
func applyPublishedTriggers(raw []byte, log *logger.Logger) {
	var received map[string]map[string][]string
	if err := json.Unmarshal(raw, &received); err != nil {
		if log != nil {
			log.Warn("commands: received malformed triggers over nats — keeping previous", logger.Error(err))
		}
		return
	}
	reloadMu.Lock()
	defer reloadMu.Unlock()
	merged := freshTriggerBaseline()
	mergeTriggers(merged, received)
	rebuildIndex(merged)
	if log != nil {
		log.Info("commands: trigger catalog updated from nats")
	}
}
