package redisstore

import (
	"context"
	"fmt"
	"strings"

	"github.com/redis/go-redis/v9"
)

// Per-group custom command trigger words — a group admin renaming an
// existing command to its own word (e.g. "بزن" instead of the global
// default "بن" for ban), on top of (never replacing) shared/commands'
// global JSON-backed catalog. Stored directly in Redis, no Mongo layer:
// this is low-stakes, low-write-frequency config, unlike groupsettings'
// moderation-critical fields, so a plain Redis hash is enough durability
// for this feature and keeps the write path (see /setcommandword) simple.
//
// Two hashes per group, kept in sync by SetGroupCommandTrigger/
// DeleteGroupCommandTrigger:
//   - cmd:trigger_id:<group>   word (lowercased) → command ID — what
//     ResolveGroupCommandTrigger reads, on the hot path (dispatcher
//     resolving raw user text).
//   - cmd:trigger_word:<group> command ID → word — the reverse index,
//     used only to find and clear a command's *previous* custom word when
//     it's replaced, and to show a group's current overrides back to an
//     admin. Never read on the hot path.
//
// One custom word per command per group in this pass — setting a new one
// for an ID already in cmd:trigger_word replaces it, it doesn't add a
// second alias.

func groupTriggerByWordKey(groupID int64) string {
	return fmt.Sprintf("cmd:trigger_id:%d", groupID)
}

func groupTriggerByIDKey(groupID int64) string {
	return fmt.Sprintf("cmd:trigger_word:%d", groupID)
}

// ResolveGroupCommandTrigger looks up a raw word against groupID's custom
// triggers only (not the global catalog — callers combine this with
// shared/commands.Resolve, see commands.ResolveForGroup). found is false
// both when the group has no override for word and when Redis is
// unavailable — a lookup failure here must never be mistaken for "this is
// a recognized command."
func (s *Store) ResolveGroupCommandTrigger(ctx context.Context, groupID int64, word string) (id string, found bool, err error) {
	id, err = s.rdb.HGet(ctx, groupTriggerByWordKey(groupID), strings.ToLower(word)).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return id, true, nil
}

// SetGroupCommandTrigger installs word as groupID's custom trigger for
// commandID, replacing any previous custom word for that same command
// (returned as previousWord, "" if none existed) — the old word stops
// resolving to anything once this returns.
func (s *Store) SetGroupCommandTrigger(ctx context.Context, groupID int64, commandID, word string) (previousWord string, err error) {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" {
		return "", fmt.Errorf("redisstore: empty trigger word")
	}

	previousWord, err = s.rdb.HGet(ctx, groupTriggerByIDKey(groupID), commandID).Result()
	if err != nil && err != redis.Nil {
		return "", err
	}
	if err == redis.Nil {
		previousWord = ""
	}

	pipe := s.rdb.TxPipeline()
	if previousWord != "" && previousWord != word {
		pipe.HDel(ctx, groupTriggerByWordKey(groupID), previousWord)
	}
	pipe.HSet(ctx, groupTriggerByWordKey(groupID), word, commandID)
	pipe.HSet(ctx, groupTriggerByIDKey(groupID), commandID, word)
	if _, err := pipe.Exec(ctx); err != nil {
		return "", err
	}
	return previousWord, nil
}

// DeleteGroupCommandTrigger removes commandID's custom word for groupID
// (if any), reverting that command to only its global default triggers.
func (s *Store) DeleteGroupCommandTrigger(ctx context.Context, groupID int64, commandID string) error {
	word, err := s.rdb.HGet(ctx, groupTriggerByIDKey(groupID), commandID).Result()
	if err == redis.Nil {
		return nil
	}
	if err != nil {
		return err
	}
	pipe := s.rdb.TxPipeline()
	pipe.HDel(ctx, groupTriggerByWordKey(groupID), word)
	pipe.HDel(ctx, groupTriggerByIDKey(groupID), commandID)
	_, err = pipe.Exec(ctx)
	return err
}

// GetGroupCommandTriggerWord returns commandID's current custom word for
// groupID, if any — used to show an admin what's already set before they
// overwrite it.
func (s *Store) GetGroupCommandTriggerWord(ctx context.Context, groupID int64, commandID string) (word string, found bool, err error) {
	word, err = s.rdb.HGet(ctx, groupTriggerByIDKey(groupID), commandID).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return word, true, nil
}
