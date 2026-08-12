package nsfwmodel

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	scansTotal = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "nsfw_classifier_scans_total",
	}, []string{"type", "result"})

	scanDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "nsfw_classifier_scan_seconds",
		Buckets: []float64{0.01, 0.05, 0.1, 0.25, 0.5, 1, 2},
	})
)

// ImageResult is the output of image classification.
type ImageResult struct {
	NSFW       bool
	Confidence float64
	Categories []Category
}

type Category struct {
	Label string
	Score float64
}

// TextResult is the output of profile text classification.
type TextResult struct {
	IsScam     bool
	IsPorn     bool
	Confidence float64
	Reason     string
}

// ── Cache ─────────────────────────────────────────────────────────────────────

type cacheEntry struct {
	result  ImageResult
	expires time.Time
}

type resultCache struct {
	mu      sync.RWMutex
	entries map[string]cacheEntry
	ttl     time.Duration
}

func newCache(ttl time.Duration) *resultCache {
	c := &resultCache{
		entries: make(map[string]cacheEntry),
		ttl:     ttl,
	}
	go c.evict()
	return c
}

func (c *resultCache) get(key string) (ImageResult, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if e, ok := c.entries[key]; ok && time.Now().Before(e.expires) {
		return e.result, true
	}
	return ImageResult{}, false
}

func (c *resultCache) set(key string, r ImageResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = cacheEntry{result: r, expires: time.Now().Add(c.ttl)}
}

func (c *resultCache) evict() {
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		now := time.Now()
		c.mu.Lock()
		for k, e := range c.entries {
			if now.After(e.expires) {
				delete(c.entries, k)
			}
		}
		c.mu.Unlock()
	}
}

// ── Image Classifier ──────────────────────────────────────────────────────────

// ImageClassifier classifies images using extracted visual features.
// It uses a two-stage approach:
//  1. Fast heuristic: skin-tone ratio + brightness + saturation analysis
//  2. (Optional) ONNX REST endpoint for heavy CNN inference
//
// The heuristic alone catches most obvious NSFW content quickly.
// For production, point ONNX_ENDPOINT to a Triton/TorchServe instance.
type ImageClassifier struct {
	onnxEndpoint string
	threshold    float64
	httpClient   *http.Client
	cache        *resultCache
	log          *logger.Logger
}

func NewImageClassifier(onnxEndpoint string, threshold float64, log *logger.Logger) *ImageClassifier {
	return &ImageClassifier{
		onnxEndpoint: onnxEndpoint,
		threshold:    threshold,
		httpClient:   &http.Client{Timeout: 10 * time.Second},
		cache:        newCache(5 * time.Minute),
		log:          log,
	}
}

// Classify takes raw image bytes and returns an ImageResult.
func (c *ImageClassifier) Classify(ctx context.Context, imgBytes []byte) (ImageResult, error) {
	start := time.Now()
	defer func() { scanDuration.Observe(time.Since(start).Seconds()) }()

	// Cache key = SHA-256 of raw bytes
	cacheKey := fmt.Sprintf("%x", sha256.Sum256(imgBytes))
	if cached, ok := c.cache.get(cacheKey); ok {
		return cached, nil
	}

	img, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return ImageResult{}, fmt.Errorf("decode image: %w", err)
	}

	var result ImageResult

	// Stage 1: heuristic scoring (always runs, fast)
	heuristicScore := c.heuristicScore(img)

	// Stage 2: ONNX inference (if endpoint configured)
	if c.onnxEndpoint != "" {
		onnxScore, err := c.onnxInference(ctx, imgBytes)
		if err != nil {
			c.log.Warn("onnx inference failed — using heuristic only", logger.Error(err))
			result = c.buildResult(heuristicScore, "heuristic")
		} else {
			// Weighted average: 30% heuristic, 70% ONNX
			combined := heuristicScore*0.30 + onnxScore*0.70
			result = c.buildResult(combined, "onnx+heuristic")
		}
	} else {
		result = c.buildResult(heuristicScore, "heuristic")
	}

	c.cache.set(cacheKey, result)

	label := "clean"
	if result.NSFW {
		label = "nsfw"
	}
	scansTotal.WithLabelValues("image", label).Inc()

	return result, nil
}

func (c *ImageClassifier) buildResult(score float64, method string) ImageResult {
	return ImageResult{
		NSFW:       score >= c.threshold,
		Confidence: round(score, 4),
		Categories: []Category{
			{Label: "nsfw", Score: round(score, 4)},
			{Label: "safe", Score: round(1-score, 4)},
			{Label: "method:" + method, Score: 1.0},
		},
	}
}

// heuristicScore returns a 0–1 NSFW probability based on visual features.
// Uses skin-tone ratio, saturation, and brightness heuristics.
// Not a replacement for CNN inference, but a fast first pass.
func (c *ImageClassifier) heuristicScore(img image.Image) float64 {
	bounds := img.Bounds()
	w, h := bounds.Max.X-bounds.Min.X, bounds.Max.Y-bounds.Min.Y
	total := w * h
	if total == 0 {
		return 0
	}

	// Sample every 4th pixel for speed
	step := 4
	skinPixels := 0
	highSatPixels := 0
	sampleCount := 0

	for y := bounds.Min.Y; y < bounds.Max.Y; y += step {
		for x := bounds.Min.X; x < bounds.Max.X; x += step {
			r, g, b, _ := img.At(x, y).RGBA()
			rf := float64(r) / 65535.0
			gf := float64(g) / 65535.0
			bf := float64(b) / 65535.0

			if isSkinTone(rf, gf, bf) {
				skinPixels++
			}

			_, s, _ := rgbToHSV(rf, gf, bf)
			if s > 0.4 {
				highSatPixels++
			}
			sampleCount++
		}
	}

	if sampleCount == 0 {
		return 0
	}

	skinRatio := float64(skinPixels) / float64(sampleCount)
	satRatio := float64(highSatPixels) / float64(sampleCount)

	// Scoring formula:
	// High skin ratio is the primary signal.
	// High saturation amplifies it (skin is naturally lower-sat in real photos).
	score := skinRatio*0.7 + satRatio*0.1

	// Clamp
	if score > 1.0 {
		score = 1.0
	}
	return score
}

// isSkinTone returns true if the RGB color falls within human skin tone range.
// Uses the Kovac et al. RGB skin detection model as baseline.
func isSkinTone(r, g, b float64) bool {
	R := r * 255
	G := g * 255
	B := b * 255

	return R > 95 && G > 40 && B > 20 &&
		R > G && R > B &&
		(R-G) > 15 &&
		math.Abs(float64(R-G)) > 15 &&
		(max64(R, G, B)-min64(R, G, B)) > 15
}

func rgbToHSV(r, g, b float64) (h, s, v float64) {
	maxC := math.Max(r, math.Max(g, b))
	minC := math.Min(r, math.Min(g, b))
	v = maxC
	delta := maxC - minC
	if maxC == 0 {
		return 0, 0, 0
	}
	s = delta / maxC
	if delta == 0 {
		return 0, s, v
	}
	switch maxC {
	case r:
		h = (g - b) / delta
	case g:
		h = 2 + (b-r)/delta
	default:
		h = 4 + (r-g)/delta
	}
	h /= 6
	if h < 0 {
		h++
	}
	return h, s, v
}

// ── ONNX REST inference ────────────────────────────────────────────────────────

// onnxInference calls a Triton Inference Server (or compatible) REST endpoint.
// Request format: standard Triton v2 KServe HTTP API.
func (c *ImageClassifier) onnxInference(ctx context.Context, imgBytes []byte) (float64, error) {
	// Resize to 224×224 for typical CNN input
	resized, err := resizeJPEG(imgBytes, 224, 224)
	if err != nil {
		return 0, fmt.Errorf("resize: %w", err)
	}

	// KServe v2 inference request
	payload := map[string]any{
		"inputs": []map[string]any{{
			"name":     "input",
			"shape":    []int{1, 224, 224, 3},
			"datatype": "FP32",
			"data":     imageToFloats(resized),
		}},
	}

	body, err := json.Marshal(payload)
	if err != nil {
		return 0, err
	}

	req, err := http.NewRequestWithContext(ctx, "POST", c.onnxEndpoint+"/v2/models/nsfw/infer", bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return 0, fmt.Errorf("onnx http: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("onnx status %d", resp.StatusCode)
	}

	var result struct {
		Outputs []struct {
			Data []float64 `json:"data"`
		} `json:"outputs"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&result); err != nil {
		return 0, fmt.Errorf("decode response: %w", err)
	}

	if len(result.Outputs) == 0 || len(result.Outputs[0].Data) == 0 {
		return 0, fmt.Errorf("empty output from model")
	}

	// Model outputs [safe_score, nsfw_score] — take nsfw (index 1)
	if len(result.Outputs[0].Data) > 1 {
		return result.Outputs[0].Data[1], nil
	}
	return result.Outputs[0].Data[0], nil
}

// ── Text / Profile Classifier ─────────────────────────────────────────────────

// ProfileClassifier classifies user bios and names for scam/porn indicators.
// Uses a weighted keyword scoring approach with Persian + English patterns.
type ProfileClassifier struct {
	scamPatterns []scoredPattern
	pornPatterns []scoredPattern
	threshold    float64
}

type scoredPattern struct {
	keywords []string
	weight   float64
}

func NewProfileClassifier(threshold float64) *ProfileClassifier {
	return &ProfileClassifier{
		threshold: threshold,
		scamPatterns: []scoredPattern{
			{keywords: []string{"سود تضمینی", "guaranteed profit", "guaranteed return"}, weight: 0.90},
			{keywords: []string{"سرمایه گذاری", "investment opportunity", "invest now"}, weight: 0.70},
			{keywords: []string{"درآمد دلاری", "dollar income", "earn in dollars"}, weight: 0.80},
			{keywords: []string{"فارکس", "forex", "fx trading", "fx signal"}, weight: 0.75},
			{keywords: []string{"باینری", "binary option", "binary trade"}, weight: 0.85},
			{keywords: []string{"ارز دیجیتال سود", "crypto profit", "crypto signal"}, weight: 0.72},
			{keywords: []string{"پانل", "reseller panel", "smm panel"}, weight: 0.65},
			{keywords: []string{"300%", "500%", "1000%", "x10", "x100"}, weight: 0.80},
			{keywords: []string{"واریز", "برداشت روزانه", "daily withdrawal"}, weight: 0.70},
			{keywords: []string{"پامپ", "pump and dump", "pump signal"}, weight: 0.85},
		},
		pornPatterns: []scoredPattern{
			{keywords: []string{"18+", "+18", "adults only", "adult content"}, weight: 0.85},
			{keywords: []string{"onlyfans", "only fans"}, weight: 0.90},
			{keywords: []string{"nude", "naked", "xxx", "porn"}, weight: 0.95},
			{keywords: []string{"سکسی", "لخت", "عکس خصوصی"}, weight: 0.95},
			{keywords: []string{"escort", "cam girl", "cam boy"}, weight: 0.90},
			{keywords: []string{"hot girls", "hot guys", "naughty"}, weight: 0.70},
		},
	}
}

func (p *ProfileClassifier) Classify(text string) TextResult {
	lower := strings.ToLower(text)

	scamScore := p.scorePatterns(lower, p.scamPatterns)
	pornScore := p.scorePatterns(lower, p.pornPatterns)

	isScam := scamScore >= p.threshold
	isPorn := pornScore >= p.threshold

	confidence := math.Max(scamScore, pornScore)
	reason := ""
	if isScam {
		reason = fmt.Sprintf("investment/crypto scam (%.0f%%)", scamScore*100)
	} else if isPorn {
		reason = fmt.Sprintf("adult content (%.0f%%)", pornScore*100)
	}

	label := "clean"
	if isScam || isPorn {
		label = "flagged"
	}
	scansTotal.WithLabelValues("profile", label).Inc()

	return TextResult{
		IsScam:     isScam,
		IsPorn:     isPorn,
		Confidence: round(confidence, 4),
		Reason:     reason,
	}
}

// scorePatterns returns the max weighted score across all matched patterns.
// Multiple keyword hits within one pattern amplify the score.
func (p *ProfileClassifier) scorePatterns(text string, patterns []scoredPattern) float64 {
	maxScore := 0.0
	for _, pat := range patterns {
		hitCount := 0
		for _, kw := range pat.keywords {
			if strings.Contains(text, kw) {
				hitCount++
			}
		}
		if hitCount == 0 {
			continue
		}
		// Multiple hits increase score: score = weight * (1 + 0.1*(hits-1))
		score := pat.weight * (1.0 + 0.10*float64(hitCount-1))
		if score > 1.0 {
			score = 1.0
		}
		if score > maxScore {
			maxScore = score
		}
	}
	return maxScore
}

// ── Image utilities ───────────────────────────────────────────────────────────

// resizeJPEG resizes image bytes to w×h using nearest-neighbour sampling.
func resizeJPEG(imgBytes []byte, w, h int) (image.Image, error) {
	src, _, err := image.Decode(bytes.NewReader(imgBytes))
	if err != nil {
		return nil, err
	}

	srcBounds := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))

	srcW := srcBounds.Max.X - srcBounds.Min.X
	srcH := srcBounds.Max.Y - srcBounds.Min.Y

	for dy := 0; dy < h; dy++ {
		for dx := 0; dx < w; dx++ {
			sx := srcBounds.Min.X + dx*srcW/w
			sy := srcBounds.Min.Y + dy*srcH/h
			dst.Set(dx, dy, src.At(sx, sy))
		}
	}
	return dst, nil
}

// imageToFloats converts an image to a flat float32 slice (H×W×C, RGB, 0–1).
func imageToFloats(img image.Image) []float32 {
	bounds := img.Bounds()
	w := bounds.Max.X - bounds.Min.X
	h := bounds.Max.Y - bounds.Min.Y
	out := make([]float32, h*w*3)
	idx := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			out[idx] = float32(r) / 65535.0
			out[idx+1] = float32(g) / 65535.0
			out[idx+2] = float32(b) / 65535.0
			idx += 3
		}
	}
	return out
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func round(v float64, decimals int) float64 {
	pow := math.Pow(10, float64(decimals))
	return math.Round(v*pow) / pow
}

func max64(a, b, c float64) float64 { return math.Max(a, math.Max(b, c)) }
func min64(a, b, c float64) float64 { return math.Min(a, math.Min(b, c)) }

// colorModel satisfies the color.Color interface for testing.
var _ color.Color = color.RGBA{}
