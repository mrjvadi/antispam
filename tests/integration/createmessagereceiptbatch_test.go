package integration_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/pgstore"
)

// createmessagereceiptbatch_test.go covers Lever 2 batching's Bucket C item
// 3: pgstore.CreateMessageReceiptBatch, the cross-message batching
// counterpart to CreateMessageReceipt (services/action-worker/actionworker/
// messagereceiptbatch.go's own consumer). Same real-or-skip Postgres
// convention as upsertgroupmemberbatchmulti_test.go, same package.

func TestCreateMessageReceiptBatch_AllSucceedLandEveryRow(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}
	db := rawPG(t)
	ctx := context.Background()

	base := time.Now().UnixNano()
	now := time.Now().UTC().Truncate(time.Second)
	due := now.Add(time.Hour)

	requests := make([]pgstore.MessageReceiptBatchRequest, 0, 3)
	for i := 0; i < 3; i++ {
		requests = append(requests, pgstore.MessageReceiptBatchRequest{
			Receipt: pgstore.TelegramMessageReceipt{
				ActionID:     fmt.Sprintf("batch-test-%d-%d", base, i),
				ChatID:       -(base + int64(i)),
				MessageID:    base + int64(i) + 1,
				SenderBotID:  555,
				Surface:      "send_message",
				SentAt:       now,
				LifetimeMode: "duration",
				DeleteDueAt:  &due,
			},
			DeadlineAfter: 24 * time.Hour,
		})
	}
	t.Cleanup(func() {
		for _, r := range requests {
			_, _ = db.ExecContext(ctx, `DELETE FROM message_cleanup_jobs WHERE chat_id = $1 AND message_id = $2`, r.Receipt.ChatID, r.Receipt.MessageID)
			_, _ = db.ExecContext(ctx, `DELETE FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, r.Receipt.ChatID, r.Receipt.MessageID)
		}
	})

	succeeded, err := pg.CreateMessageReceiptBatch(ctx, requests)
	require.NoError(t, err)
	require.Len(t, succeeded, len(requests))
	for i, ok := range succeeded {
		require.Truef(t, ok, "request %d expected to succeed", i)
	}

	for _, r := range requests {
		var receiptCount, jobCount int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, r.Receipt.ChatID, r.Receipt.MessageID).Scan(&receiptCount))
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM message_cleanup_jobs WHERE chat_id = $1 AND message_id = $2`, r.Receipt.ChatID, r.Receipt.MessageID).Scan(&jobCount))
		require.Equal(t, 1, receiptCount, "receipt for (%d,%d) should have landed", r.Receipt.ChatID, r.Receipt.MessageID)
		require.Equal(t, 1, jobCount, "paired cleanup job for (%d,%d) should have landed (DeleteDueAt was set)", r.Receipt.ChatID, r.Receipt.MessageID)
	}
}

// TestCreateMessageReceiptBatch_OneBadRowRollsBackOnlyItself manufactures a
// genuine per-row failure via telegram_message_receipts' own real UNIQUE
// (chat_id, message_id) constraint (023_message_lifecycle.sql) — a
// distinct ActionID (so it passes createMessageReceiptRow's own
// duplicate-ActionID pre-check, which only looks at action_id) targeting a
// (chat_id, message_id) pair a row already occupies is a genuine,
// server-rejected write, exercising the exact SAVEPOINT/ROLLBACK TO
// SAVEPOINT path this method exists for.
func TestCreateMessageReceiptBatch_OneBadRowRollsBackOnlyItself(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}
	db := rawPG(t)
	ctx := context.Background()

	base := time.Now().UnixNano()
	now := time.Now().UTC().Truncate(time.Second)

	goodChatID1, goodMsgID1 := -(base + 1), base+11
	collidingChatID, collidingMsgID := -(base + 2), base+22
	goodChatID2, goodMsgID2 := -(base + 3), base+33

	// Pre-existing row occupying (collidingChatID, collidingMsgID) — inserted
	// directly, not via the method under test, so the batch's own attempt at
	// the same pair is a genuine UNIQUE-violation INSERT, not a duplicate
	// ActionID the pre-check would gracefully treat as "already landed".
	_, err = db.ExecContext(ctx, `
		INSERT INTO telegram_message_receipts (action_id, chat_id, message_id, sender_bot_id, surface, sent_at, lifetime_mode)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, fmt.Sprintf("pre-existing-%d", base), collidingChatID, collidingMsgID, 555, "send_message", now, "keep")
	require.NoError(t, err)

	t.Cleanup(func() {
		for _, pair := range [][2]int64{{goodChatID1, goodMsgID1}, {collidingChatID, collidingMsgID}, {goodChatID2, goodMsgID2}} {
			_, _ = db.ExecContext(ctx, `DELETE FROM message_cleanup_jobs WHERE chat_id = $1 AND message_id = $2`, pair[0], pair[1])
			_, _ = db.ExecContext(ctx, `DELETE FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, pair[0], pair[1])
		}
	})

	requests := []pgstore.MessageReceiptBatchRequest{
		{Receipt: pgstore.TelegramMessageReceipt{ActionID: fmt.Sprintf("good-1-%d", base), ChatID: goodChatID1, MessageID: goodMsgID1, SenderBotID: 555, Surface: "send_message", SentAt: now, LifetimeMode: "keep"}},
		{Receipt: pgstore.TelegramMessageReceipt{ActionID: fmt.Sprintf("colliding-%d", base), ChatID: collidingChatID, MessageID: collidingMsgID, SenderBotID: 555, Surface: "send_message", SentAt: now, LifetimeMode: "keep"}},
		{Receipt: pgstore.TelegramMessageReceipt{ActionID: fmt.Sprintf("good-2-%d", base), ChatID: goodChatID2, MessageID: goodMsgID2, SenderBotID: 555, Surface: "send_message", SentAt: now, LifetimeMode: "keep"}},
	}

	succeeded, err := pg.CreateMessageReceiptBatch(ctx, requests)
	require.NoError(t, err, "the whole-batch call itself must succeed even though one row inside it fails")
	require.Len(t, succeeded, 3)
	require.True(t, succeeded[0], "good row 1 must have committed")
	require.False(t, succeeded[1], "the (chat_id, message_id)-colliding row must have been rolled back to its savepoint")
	require.True(t, succeeded[2], "good row 2 must have committed despite row 1's failure")

	var count int
	require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, collidingChatID, collidingMsgID).Scan(&count))
	require.Equal(t, 1, count, "only the pre-existing row should occupy this (chat_id, message_id) pair — the batch's own attempt must not have landed a second row")

	var actionID string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT action_id FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, collidingChatID, collidingMsgID).Scan(&actionID))
	require.Equal(t, fmt.Sprintf("pre-existing-%d", base), actionID, "the pre-existing row must be untouched")

	for _, pair := range [][2]int64{{goodChatID1, goodMsgID1}, {goodChatID2, goodMsgID2}} {
		var c int
		require.NoError(t, db.QueryRowContext(ctx, `SELECT COUNT(*) FROM telegram_message_receipts WHERE chat_id = $1 AND message_id = $2`, pair[0], pair[1]).Scan(&c))
		require.Equal(t, 1, c, "good row (%d,%d) should have landed", pair[0], pair[1])
	}
}

func TestCreateMessageReceiptBatch_EmptyInputIsNoop(t *testing.T) {
	log := logger.Nop()
	pg, err := pgstore.New(log)
	if err != nil {
		t.Skipf("Postgres not available: %v", err)
	}
	defer pg.Close()
	if err := pg.Ping(context.Background()); err != nil {
		t.Skipf("Postgres not reachable: %v", err)
	}

	succeeded, err := pg.CreateMessageReceiptBatch(context.Background(), nil)
	require.NoError(t, err)
	require.Nil(t, succeeded)
}
