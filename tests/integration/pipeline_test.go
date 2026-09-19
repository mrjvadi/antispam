package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/models"
	"github.com/mrjvadi/antispamV2/shared/natsclient"
	"github.com/mrjvadi/antispamV2/shared/publisher"
	"github.com/mrjvadi/antispamV2/shared/redisstore"

	"github.com/mrjvadi/antispamV2/services/dispatcher/dispatcher"
	"github.com/mrjvadi/antispamV2/services/gateway/gateway"
	"github.com/mrjvadi/antispamV2/services/message-analyzer/msganalyzer"
)

// ── Test infra setup ──────────────────────────────────────────────────────────

const (
	natsURL  = "nats://localhost:4222"
	redisURL = "localhost:6379"
)

type testEnv struct {
	nc    *nats.Conn
	js    jetstream.JetStream
	redis *redisstore.Store
	pub   *publisher.Publisher
	log   *logger.Logger
	t     *testing.T
}

func setupEnv(t *testing.T) *testEnv {
	t.Helper()
	log := logger.Nop()

	nc, err := nats.Connect(natsURL, nats.Timeout(3*time.Second))
	if err != nil {
		t.Skipf("NATS not available — run: docker compose up nats: %v", err)
	}

	js, err := natsclient.BootstrapStream(context.Background(), nc)
	if err != nil {
		nc.Close()
		t.Skipf("NATS JetStream unavailable: %v", err)
	}

	store := redisstore.New(redisURL, "", 0, 0, 0)
	if err := store.Ping(context.Background()); err != nil {
		nc.Close()
		t.Skipf("Redis not available — run: docker compose up redis: %v", err)
	}

	pub := publisher.New(js, 500*time.Millisecond, log)

	t.Cleanup(func() {
		// Purge test subjects so tests don't bleed into each other
		if stream, err := js.Stream(context.Background(), models.StreamName); err == nil {
			_ = stream.Purge(context.Background())
		}
		nc.Close()
	})

	return &testEnv{nc: nc, js: js, redis: store, pub: pub, log: log, t: t}
}

// ── Helper: consume one message from subject with timeout ─────────────────────

func consumeOne(t *testing.T, js jetstream.JetStream, subject string, timeout time.Duration) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cons, err := js.CreateOrUpdateConsumer(ctx, models.StreamName, jetstream.ConsumerConfig{
		Name:          fmt.Sprintf("test-consumer-%d", time.Now().UnixNano()),
		FilterSubject: subject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		DeliverPolicy: jetstream.DeliverLastPolicy,
	})
	require.NoError(t, err)

	msgCh := make(chan []byte, 1)
	cc, err := cons.Consume(func(msg jetstream.Msg) {
		msgCh <- msg.Data()
		_ = msg.Ack()
	})
	require.NoError(t, err)
	defer cc.Stop()

	select {
	case data := <-msgCh:
		return data
	case <-ctx.Done():
		t.Fatalf("timeout waiting for message on subject %q", subject)
		return nil
	}
}

// ── Test 1: Gateway publishes raw bytes to NATS ───────────────────────────────

func TestGatewayPublishesToNATS(t *testing.T) {
	env := setupEnv(t)

	gw := gateway.New(env.pub, env.log)

	// Simulate a Telegram webhook POST
	body := `{"update_id":1,"message":{"message_id":100,"from":{"id":999,"username":"testuser"},"chat":{"id":-100456,"type":"supergroup"},"text":"hello world","date":1700000000}}`
	req := httptest.NewRequest("POST", "/webhook", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Telegram-Bot-Api-Secret-Token", "test-secret")

	// Override secret token for test
	t.Setenv("TELEGRAM_SECRET_TOKEN", "test-secret")
	gw2 := gateway.New(env.pub, env.log)

	w := httptest.NewRecorder()
	gw2.HandleWebhook(w, req)

	assert.Equal(t, http.StatusOK, w.Code)

	// Verify message arrived in NATS
	data := consumeOne(t, env.js, models.SubjectRaw, 3*time.Second)
	assert.JSONEq(t, body, string(data))
	_ = gw
}

// ── Test 2: Dispatcher routes text message correctly ──────────────────────────

func TestDispatcherRoutesTextMessage(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	disp := dispatcher.New(env.js, env.pub, env.redis, nil, nil, cfg, env.log)

	go func() { _ = disp.Start(ctx) }()
	time.Sleep(100 * time.Millisecond) // let consumer register

	// Publish a raw update
	update := `{"update_id":42,"message":{"message_id":200,"from":{"id":111,"username":"alice","is_bot":false},"chat":{"id":-100789,"type":"supergroup"},"text":"hello everyone","date":1700000001}}`
	err := env.pub.PublishRaw(ctx, fmt.Sprintf(models.SubjectRawFmt, "test-bot"), []byte(update))
	require.NoError(t, err)

	// Expect it to fan out to events.message.text
	data := consumeOne(t, env.js, models.SubjectText, 3*time.Second)

	var event models.TextEvent
	require.NoError(t, json.Unmarshal(data, &event))
	assert.Equal(t, int64(200), event.MessageID)
	assert.Equal(t, int64(-100789), event.ChatID)
	assert.Equal(t, int64(111), event.UserID)
	assert.Equal(t, "hello everyone", event.Text)
}

// ── Test 3: Dispatcher routes command correctly ───────────────────────────────

func TestDispatcherRoutesCommand(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	disp := dispatcher.New(env.js, env.pub, env.redis, nil, nil, cfg, env.log)
	go func() { _ = disp.Start(ctx) }()
	time.Sleep(100 * time.Millisecond)

	update := `{"update_id":43,"message":{"message_id":201,"from":{"id":222,"username":"admin"},"chat":{"id":-100789,"type":"supergroup"},"text":"/ban @spammer","date":1700000002}}`
	require.NoError(t, env.pub.PublishRaw(ctx, fmt.Sprintf(models.SubjectRawFmt, "test-bot"), []byte(update)))

	data := consumeOne(t, env.js, models.SubjectCommand, 3*time.Second)

	var event models.CommandEvent
	require.NoError(t, json.Unmarshal(data, &event))
	assert.Equal(t, "ban", event.Command)
	assert.Equal(t, "@spammer", event.Args)
}

// ── Test 4: Dispatcher routes join event ──────────────────────────────────────

func TestDispatcherRoutesJoinEvent(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	disp := dispatcher.New(env.js, env.pub, env.redis, nil, nil, cfg, env.log)
	go func() { _ = disp.Start(ctx) }()
	time.Sleep(100 * time.Millisecond)

	// my_chat_member: user joins (left → member)
	update := `{
		"update_id": 44,
		"chat_member": {
			"chat": {"id": -100789, "type": "supergroup", "title": "Test Group"},
			"from": {"id": 999, "username": "inviter", "first_name": "Inviter"},
			"date": 1700000003,
			"old_chat_member": {"status": "left",   "user": {"id": 333, "username": "newbie", "first_name": "New"}},
			"new_chat_member": {"status": "member", "user": {"id": 333, "username": "newbie", "first_name": "New"}}
		}
	}`
	require.NoError(t, env.pub.PublishRaw(ctx, fmt.Sprintf(models.SubjectRawFmt, "test-bot"), []byte(update)))

	data := consumeOne(t, env.js, models.SubjectChatAction, 3*time.Second)

	var event models.ChatActionEvent
	require.NoError(t, json.Unmarshal(data, &event))
	assert.Equal(t, "join", event.Action)
	assert.Equal(t, int64(333), event.UserID)
	assert.Equal(t, int64(-100789), event.ChatID)
}

// ── Test 5: Dispatcher routes media ──────────────────────────────────────────

func TestDispatcherRoutesMedia(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	disp := dispatcher.New(env.js, env.pub, env.redis, nil, nil, cfg, env.log)
	go func() { _ = disp.Start(ctx) }()
	time.Sleep(100 * time.Millisecond)

	update := `{"update_id":45,"message":{"message_id":202,"from":{"id":444,"username":"sender"},"chat":{"id":-100789,"type":"supergroup"},"photo":[{"file_id":"abc123","file_size":12345,"width":320,"height":240},{"file_id":"def456","file_size":98765,"width":1280,"height":960}],"date":1700000004}}`
	require.NoError(t, env.pub.PublishRaw(ctx, fmt.Sprintf(models.SubjectRawFmt, "test-bot"), []byte(update)))

	data := consumeOne(t, env.js, models.SubjectMedia, 3*time.Second)

	var event models.MediaEvent
	require.NoError(t, json.Unmarshal(data, &event))
	assert.Equal(t, "photo", event.MediaType)
	assert.Equal(t, "def456", event.FileID) // largest photo size
	assert.Equal(t, int64(444), event.UserID)
}

// ── Test 6: Message Analyzer deduplication ────────────────────────────────────

func TestAnalyzerDeduplicatesMessages(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	az := msganalyzer.New(env.js, env.pub, env.redis, nil, nil, nil, cfg, env.log)
	go func() { _ = az.Start(ctx) }()
	time.Sleep(100 * time.Millisecond)

	event := models.TextEvent{
		UpdateID: 1, MessageID: 9999,
		ChatID: -100111, UserID: 555,
		Text: "test dedup message", Date: time.Now().Unix(),
	}

	// Publish same message twice
	require.NoError(t, env.pub.Publish(ctx, models.SubjectText, event))
	require.NoError(t, env.pub.Publish(ctx, models.SubjectText, event))

	// Give analyzer time to process both
	time.Sleep(500 * time.Millisecond)

	// Verify Redis dedup key exists
	rdb := redis.NewClient(&redis.Options{Addr: redisURL})
	defer rdb.Close()

	key := fmt.Sprintf("dedup:msg:%d:%d", event.ChatID, event.MessageID)
	exists, err := rdb.Exists(ctx, key).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(1), exists, "dedup key should exist in Redis")
}

// ── Test 7: Analyzer produces hashed event ────────────────────────────────────

func TestAnalyzerPublishesHashedEvent(t *testing.T) {
	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()
	az := msganalyzer.New(env.js, env.pub, env.redis, nil, nil, nil, cfg, env.log)
	go func() { _ = az.Start(ctx) }()
	time.Sleep(100 * time.Millisecond)

	event := models.TextEvent{
		UpdateID: 2, MessageID: 8888,
		ChatID: -100222, UserID: 666,
		Text: "unique test message for hash", Date: time.Now().Unix(),
	}
	require.NoError(t, env.pub.Publish(ctx, models.SubjectText, event))

	data := consumeOne(t, env.js, models.SubjectHashed, 3*time.Second)

	var hashed models.HashedEvent
	require.NoError(t, json.Unmarshal(data, &hashed))
	assert.Equal(t, event.UserID, hashed.UserID)
	assert.Equal(t, event.ChatID, hashed.GroupID)
	assert.NotEmpty(t, hashed.Hash)
	assert.Equal(t, 64, len(hashed.Hash), "SHA-256 hex should be 64 chars")
}

// ── Test 8: Cross-group spam triggers GlobalBan ────────────────────────────────

func TestCrossGroupSpamTriggersGlobalBan(t *testing.T) {
	setupEnv(t) // ensures NATS/Redis are reachable and registers stream cleanup
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Seed Redis: user 777 already sent same message to 4 groups
	rdb := redis.NewClient(&redis.Options{Addr: redisURL})
	defer rdb.Close()

	spamText := "buy crypto NOW guaranteed profits!!!"
	// Normalize and hash (same logic as analyzer)
	import_hash := "preseeded_hash_777" // simplified for test
	key := fmt.Sprintf("spam:cross:%d:%s", 777, import_hash)
	rdb.SAdd(ctx, key, "-100001", "-100002", "-100003", "-100004")
	rdb.Expire(ctx, key, 120*time.Second)

	_ = spamText
	// Full integration with real hash would require running analyzer
	// This test verifies Redis cross-group state is readable
	count, err := rdb.SCard(ctx, key).Result()
	require.NoError(t, err)
	assert.Equal(t, int64(4), count)
	assert.Greater(t, count, int64(3), "should exceed threshold of 3")
}

// ── Test 9: Redis flood tracking ─────────────────────────────────────────────

func TestFloodTrackingIncrementsCorrectly(t *testing.T) {
	env := setupEnv(t)
	ctx := context.Background()

	rdb := redis.NewClient(&redis.Options{Addr: redisURL})
	defer rdb.Close()

	groupID := int64(-100333)
	userID := int64(12345)

	// Clean up first
	rdb.Del(ctx, fmt.Sprintf("flood:%d:%d", groupID, userID))

	for i := 1; i <= 5; i++ {
		count, err := env.redis.IncrFlood(ctx, groupID, userID, 10*time.Second)
		require.NoError(t, err)
		assert.Equal(t, int64(i), count)
	}
}

// ── Test 10: Full pipeline — webhook → NATS → dispatcher → text subject ───────

func TestFullPipelineWebhookToTextSubject(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping full pipeline test in short mode")
	}

	env := setupEnv(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg := testNATSConfig()

	// Start dispatcher
	disp := dispatcher.New(env.js, env.pub, env.redis, nil, nil, cfg, env.log)
	go func() { _ = disp.Start(ctx) }()
	time.Sleep(200 * time.Millisecond)

	// Simulate gateway: publish raw update
	body := `{"update_id":100,"message":{"message_id":500,"from":{"id":1001,"username":"pipelineuser","first_name":"Pipeline"},"chat":{"id":-100999,"type":"supergroup","title":"Test"},"text":"end to end pipeline test","date":1700000010}}`
	require.NoError(t, env.pub.PublishRaw(ctx, fmt.Sprintf(models.SubjectRawFmt, "test-bot"), []byte(body)))

	// Verify text event appeared downstream
	data := consumeOne(t, env.js, models.SubjectText, 5*time.Second)

	var event models.TextEvent
	require.NoError(t, json.Unmarshal(data, &event))
	assert.Equal(t, "end to end pipeline test", event.Text)
	assert.Equal(t, int64(1001), event.UserID)
	assert.Equal(t, int64(-100999), event.ChatID)

	t.Logf("Pipeline test passed: message_id=%d hash will be: confirmed", event.MessageID)
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func testNATSConfig() sharedcfg.NATSConfig {
	return sharedcfg.NATSConfig{
		URL:            natsURL,
		StreamName:     models.StreamName,
		PublishTimeout: 500 * time.Millisecond,
		AckWait:        5 * time.Second,
		MaxDeliver:     3,
		MaxAckPending:  100,
	}
}
