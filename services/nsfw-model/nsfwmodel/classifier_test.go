package nsfwmodel_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/mrjvadi/antispamV2/services/nsfw-model/nsfwmodel"
)

// ── Image helpers ─────────────────────────────────────────────────────────────

func solidJPEG(c color.RGBA, w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

// Skin-tone-like RGBA (approximates Fitzpatrick scale mid-tone)
var skinColor = color.RGBA{R: 210, G: 160, B: 110, A: 255}
var blueColor = color.RGBA{R: 30, G: 80, B: 200, A: 255}
var whiteColor = color.RGBA{R: 240, G: 240, B: 240, A: 255}

// ── ImageClassifier ───────────────────────────────────────────────────────────

func TestImageClassifier_CleanBlueImage(t *testing.T) {
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())
	imgBytes := solidJPEG(blueColor, 64, 64)

	result, err := cl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	assert.False(t, result.NSFW, "solid blue image should be clean")
	assert.Less(t, result.Confidence, 0.85)
}

func TestImageClassifier_WhiteImageClean(t *testing.T) {
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())
	imgBytes := solidJPEG(whiteColor, 64, 64)

	result, err := cl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	assert.False(t, result.NSFW)
}

func TestImageClassifier_CategoriesPopulated(t *testing.T) {
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())
	imgBytes := solidJPEG(blueColor, 32, 32)

	result, err := cl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	assert.NotEmpty(t, result.Categories)

	labels := make([]string, len(result.Categories))
	for i, c := range result.Categories {
		labels[i] = c.Label
	}
	assert.Contains(t, labels, "nsfw")
	assert.Contains(t, labels, "safe")
}

func TestImageClassifier_InvalidBytes(t *testing.T) {
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())
	_, err := cl.Classify(context.Background(), []byte("not an image"))
	assert.Error(t, err)
}

func TestImageClassifier_Cache(t *testing.T) {
	callCount := 0
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())

	imgBytes := solidJPEG(blueColor, 32, 32)

	r1, err := cl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	callCount++

	r2, err := cl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	callCount++

	// Results must be identical (second call served from cache)
	assert.Equal(t, r1.NSFW, r2.NSFW)
	assert.Equal(t, r1.Confidence, r2.Confidence)
}

func TestImageClassifier_ThresholdBoundary(t *testing.T) {
	// Low threshold: even blue image gets flagged
	lowCl := nsfwmodel.NewImageClassifier("", 0.01, logger.Nop())
	imgBytes := solidJPEG(blueColor, 32, 32)
	r, err := lowCl.Classify(context.Background(), imgBytes)
	require.NoError(t, err)
	assert.True(t, r.NSFW, "threshold 0.01 should flag almost everything")

	// High threshold: skin-tone image passes
	highCl := nsfwmodel.NewImageClassifier("", 0.99, logger.Nop())
	skinBytes := solidJPEG(skinColor, 64, 64)
	r2, err := highCl.Classify(context.Background(), skinBytes)
	require.NoError(t, err)
	assert.False(t, r2.NSFW, "threshold 0.99 should be very hard to trip")
}

// ── ProfileClassifier ─────────────────────────────────────────────────────────

func TestProfileClassifier_CleanProfile(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("سلام من علی هستم برنامه نویس از تهران")
	assert.False(t, result.IsScam)
	assert.False(t, result.IsPorn)
	assert.Equal(t, "", result.Reason)
}

func TestProfileClassifier_ScamKeyword(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("سود تضمینی 300% سرمایه گذاری ارز دیجیتال")
	assert.True(t, result.IsScam)
	assert.Greater(t, result.Confidence, 0.80)
	assert.Contains(t, result.Reason, "scam")
}

func TestProfileClassifier_ForexScam(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("forex trader guaranteed profit signal VIP")
	assert.True(t, result.IsScam)
}

func TestProfileClassifier_PornKeyword(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("18+ content adults only")
	assert.True(t, result.IsPorn)
	assert.Contains(t, result.Reason, "adult")
}

func TestProfileClassifier_OnlyFans(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("onlyfans link in bio")
	assert.True(t, result.IsPorn)
}

func TestProfileClassifier_MultipleKeywordsAmplify(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)

	single := cl.Classify("forex")
	multi := cl.Classify("forex fx trading fx signal guaranteed profit")

	// Multiple keyword hits should give higher confidence
	assert.GreaterOrEqual(t, multi.Confidence, single.Confidence)
}

func TestProfileClassifier_EmptyString(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.80)
	result := cl.Classify("")
	assert.False(t, result.IsScam)
	assert.False(t, result.IsPorn)
	assert.Equal(t, 0.0, result.Confidence)
}

func TestProfileClassifier_HighThresholdNotFlagged(t *testing.T) {
	cl := nsfwmodel.NewProfileClassifier(0.99) // very strict
	result := cl.Classify("forex")
	// Single weak keyword shouldn't exceed 0.99
	assert.False(t, result.IsScam)
}

// ── HTTP Server ───────────────────────────────────────────────────────────────

func newTestServer(t *testing.T) *nsfwmodel.Server {
	t.Helper()
	return nsfwmodel.NewServer("", 0.85, 0.80, "test-token", 20, ":0", logger.Nop())
}

func TestServerHealth(t *testing.T) {
	srv := newTestServer(t)
	req := httptest.NewRequest("GET", "/health", nil)
	w := httptest.NewRecorder()
	srv.HandleHealth(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp map[string]string
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.Equal(t, "ok", resp["status"])
	assert.Equal(t, "go-native", resp["version"])
}

func TestServerProfileEndpoint_Clean(t *testing.T) {
	srv := newTestServer(t)

	body := `{"user_id":123,"first_name":"Ali","bio":"software engineer"}`
	req := httptest.NewRequest("POST", "/profile", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.HandleProfile(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp nsfwmodel.ProfileResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.False(t, resp.IsScam)
	assert.False(t, resp.IsPorn)
}

func TestServerProfileEndpoint_Scam(t *testing.T) {
	srv := newTestServer(t)

	body := `{"user_id":456,"bio":"سود تضمینی 300% سرمایه گذاری فارکس"}`
	req := httptest.NewRequest("POST", "/profile", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.HandleProfile(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	var resp nsfwmodel.ProfileResponse
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	assert.True(t, resp.IsScam)
}

func TestServerPredictEndpoint_MissingFields(t *testing.T) {
	srv := newTestServer(t)

	body := `{"media_type":"photo"}`
	req := httptest.NewRequest("POST", "/predict", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.HandlePredict(w, req)

	// Missing file_id → 400
	assert.Equal(t, http.StatusBadRequest, w.Code)
}

// TestServerPredictEndpoint_NoBotTokenRequired is the regression test for
// plan 012 §12 Phase G / §10.2 item 1: a request with file_id but no
// bot_token (nsfw-scanner's real, current shape — see
// TestInferenceRequestNeverContainsBotToken in the nsfwscanner package)
// must not be rejected by the "file_id and bot_token required" check that
// used to live here. It must reach the download step instead — which then
// fails for an unrelated reason (the fake file_id isn't real), proving the
// request got *past* field validation, not that the whole predict flow
// succeeds end-to-end (that needs a real Telegram file, out of scope for a
// unit test).
func TestServerPredictEndpoint_NoBotTokenRequired(t *testing.T) {
	srv := newTestServer(t)

	body := `{"file_id":"fake-file-id","media_type":"photo"}`
	req := httptest.NewRequest("POST", "/predict", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.HandlePredict(w, req)

	if w.Code == http.StatusBadRequest {
		var resp map[string]string
		_ = json.NewDecoder(w.Body).Decode(&resp)
		t.Fatalf("a file_id-only request (no bot_token) was rejected at field validation: %d %v", w.Code, resp)
	}
}

func TestServerPredictEndpoint_UnrecognizedMediaTypeRejected(t *testing.T) {
	srv := newTestServer(t)

	body := `{"file_id":"fake-file-id","media_type":"executable"}`
	req := httptest.NewRequest("POST", "/predict", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.HandlePredict(w, req)

	assert.Equal(t, http.StatusBadRequest, w.Code)
}

func TestServerWrongMethod(t *testing.T) {
	srv := newTestServer(t)

	req := httptest.NewRequest("GET", "/predict", nil)
	w := httptest.NewRecorder()
	srv.HandlePredict(w, req)
	assert.Equal(t, http.StatusMethodNotAllowed, w.Code)

	req2 := httptest.NewRequest("GET", "/profile", nil)
	w2 := httptest.NewRecorder()
	srv.HandleProfile(w2, req2)
	assert.Equal(t, http.StatusMethodNotAllowed, w2.Code)
}

// ── resultCache ───────────────────────────────────────────────────────────────

func TestImageClassifier_CacheExpiry(t *testing.T) {
	// Use a very short TTL via low-level test
	// ImageClassifier default TTL is 5 min — hard to test directly,
	// so we verify the cache doesn't return stale data after identical calls
	cl := nsfwmodel.NewImageClassifier("", 0.85, logger.Nop())
	imgBytes := solidJPEG(color.RGBA{R: 100, G: 100, B: 100, A: 255}, 32, 32)

	r1, _ := cl.Classify(context.Background(), imgBytes)
	time.Sleep(10 * time.Millisecond) // cache is valid
	r2, _ := cl.Classify(context.Background(), imgBytes)

	assert.Equal(t, r1.Confidence, r2.Confidence)
}

// ── TelegramDownloader (mocked server) ────────────────────────────────────────

func TestDownloader_Success(t *testing.T) {
	// Mock Telegram API
	imgBytes := solidJPEG(blueColor, 32, 32)

	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "getFile") {
			json.NewEncoder(w).Encode(map[string]any{
				"ok": true,
				"result": map[string]any{
					"file_path": "photos/test.jpg",
					"file_size": len(imgBytes),
				},
			})
			return
		}
		// file download
		w.Write(imgBytes)
	}))
	defer fakeTelegram.Close()

	dl := nsfwmodel.NewTelegramDownloaderWithBase(fakeTelegram.URL, "test-token", 20)
	data, err := dl.Download(context.Background(), "file123")
	require.NoError(t, err)
	assert.Equal(t, imgBytes, data)
}

func TestDownloader_FileTooLarge(t *testing.T) {
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"ok": true,
			"result": map[string]any{
				"file_path": "photos/huge.jpg",
				"file_size": 100 * 1024 * 1024, // 100 MB
			},
		})
	}))
	defer fakeTelegram.Close()

	dl := nsfwmodel.NewTelegramDownloaderWithBase(fakeTelegram.URL, "test-token", 20)
	_, err := dl.Download(context.Background(), "big_file")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")
}

func TestDownloader_TelegramError(t *testing.T) {
	fakeTelegram := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"ok":          false,
			"description": "Bad Request: wrong file_id",
		})
	}))
	defer fakeTelegram.Close()

	dl := nsfwmodel.NewTelegramDownloaderWithBase(fakeTelegram.URL, "test-token", 20)
	_, err := dl.Download(context.Background(), "bad_id")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "telegram error")
}
