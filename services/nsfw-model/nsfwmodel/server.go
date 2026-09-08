package nsfwmodel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/mrjvadi/antispamV2/shared/logger"
	"github.com/mrjvadi/antispamV2/shared/redisstore"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// ── Request / Response types ──────────────────────────────────────────────────

// PredictRequest deliberately carries no bot token (plan 012 §12 Phase G /
// §10.2 item 1) — s.downloader is already built once at server-construction
// time from this service's own runtime-Secret-sourced token (see NewServer
// below); no per-request token was ever actually used for the download,
// only checked for presence. A BotToken field existed here until this fix,
// requiring every caller to send a value nothing downstream consumed —
// nsfw-scanner had already stopped sending it (its own inferenceRequest
// type never had the field, proven by
// TestInferenceRequestNeverContainsBotToken), so every real predict
// request was failing the check below with 400 until this fix landed.
type PredictRequest struct {
	FileID    string `json:"file_id"`
	MediaType string `json:"media_type"`
}

// maxFileIDLen is a generous bound on Telegram's own file_id format (in
// practice well under 200 bytes) — not a real limit Telegram documents,
// but bounding it at all stops an absurdly long value from being carried
// into the download call below unexamined (plan 012 §12 Phase G item 3).
const maxFileIDLen = 512

// validMediaTypes mirrors exactly the enum nsfw-scanner already filters to
// before ever calling this service (services/nsfw-scanner/nsfwscanner/scanner.go)
// — checked again here for defense-in-depth, since a server should not
// blindly trust its caller's own validation.
var validMediaTypes = map[string]bool{
	"photo": true, "video": true, "sticker": true, "gif": true,
}

func validatePredictRequest(req PredictRequest) error {
	if req.FileID == "" {
		return errors.New("file_id required")
	}
	if len(req.FileID) > maxFileIDLen {
		return errors.New("file_id too long")
	}
	if !validMediaTypes[req.MediaType] {
		return errors.New("unrecognized media_type")
	}
	return nil
}

type PredictResponse struct {
	NSFW       bool       `json:"nsfw"`
	Confidence float64    `json:"confidence"`
	Categories []Category `json:"categories"`
	Error      string     `json:"error,omitempty"`
}

type ProfileRequest struct {
	UserID    int64  `json:"user_id"`
	Username  string `json:"username"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Bio       string `json:"bio"`
}

type ProfileResponse struct {
	IsScam     bool    `json:"is_scam"`
	IsPorn     bool    `json:"is_porn"`
	Confidence float64 `json:"confidence"`
	Reason     string  `json:"reason"`
}

// ── Server ────────────────────────────────────────────────────────────────────

type Server struct {
	imgClassifier *ImageClassifier
	txtClassifier *ProfileClassifier
	downloader    *TelegramDownloader
	log           *logger.Logger
	srv           *http.Server
}

// NewServer builds a Server whose image classifier has no result cache —
// used by tests, which have no Redis handle. Production wiring should
// prefer NewServerWithRedis.
func NewServer(
	onnxEndpoint string,
	nsfwThreshold float64,
	profileThreshold float64,
	botToken string,
	maxFileMB int,
	addr string,
	log *logger.Logger,
) *Server {
	return newServer(onnxEndpoint, nsfwThreshold, profileThreshold, botToken, maxFileMB, addr, log, nil)
}

// NewServerWithRedis builds a Server whose image classifier shares its
// result cache fleet-wide via Redis (see classifier.go's
// NewImageClassifierWithRedis) — the production path.
func NewServerWithRedis(
	onnxEndpoint string,
	nsfwThreshold float64,
	profileThreshold float64,
	botToken string,
	maxFileMB int,
	addr string,
	log *logger.Logger,
	redisCache *redisstore.Store,
) *Server {
	return newServer(onnxEndpoint, nsfwThreshold, profileThreshold, botToken, maxFileMB, addr, log, redisCache)
}

func newServer(
	onnxEndpoint string,
	nsfwThreshold float64,
	profileThreshold float64,
	botToken string,
	maxFileMB int,
	addr string,
	log *logger.Logger,
	redisCache *redisstore.Store,
) *Server {
	s := &Server{
		imgClassifier: NewImageClassifierWithRedis(onnxEndpoint, nsfwThreshold, log, redisCache),
		txtClassifier: NewProfileClassifier(profileThreshold),
		downloader:    NewTelegramDownloader(botToken, maxFileMB),
		log:           log,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/predict", s.HandlePredict)
	mux.HandleFunc("/profile", s.HandleProfile)
	mux.HandleFunc("/health", s.HandleHealth)
	mux.Handle("/metrics", promhttp.Handler())

	s.srv = &http.Server{
		Addr:         addr,
		Handler:      mux,
		ReadTimeout:  15 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	return s
}

func (s *Server) Start() error {
	s.log.Info("nsfw-model server starting", logger.String("addr", s.srv.Addr))
	return s.srv.ListenAndServe()
}

func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}

// ── Handlers ──────────────────────────────────────────────────────────────────

func (s *Server) HandlePredict(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req PredictRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, PredictResponse{Error: "invalid request body"})
		return
	}

	if err := validatePredictRequest(req); err != nil {
		writeJSON(w, http.StatusBadRequest, PredictResponse{Error: err.Error()})
		return
	}

	// Download file
	imgBytes, err := s.downloader.Download(r.Context(), req.FileID)
	if err != nil {
		s.log.Warn("download failed", logger.Error(err), logger.String("file_id", req.FileID))
		writeJSON(w, http.StatusBadGateway, PredictResponse{Error: "download failed"})
		return
	}

	// Classify
	result, err := s.imgClassifier.Classify(r.Context(), imgBytes)
	if err != nil {
		s.log.Error("classification failed", logger.Error(err))
		writeJSON(w, http.StatusInternalServerError, PredictResponse{Error: "classification failed: " + err.Error()})
		return
	}

	s.log.Info("image classified",
		logger.String("file_id", req.FileID),
		logger.String("type", req.MediaType),
		logger.Bool("nsfw", result.NSFW),
		logger.Float64("confidence", result.Confidence),
	)

	writeJSON(w, http.StatusOK, PredictResponse{
		NSFW:       result.NSFW,
		Confidence: result.Confidence,
		Categories: result.Categories,
	})
}

func (s *Server) HandleProfile(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req ProfileRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 8192)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, ProfileResponse{Reason: "invalid request"})
		return
	}

	// Combine all text fields
	combined := req.FirstName + " " + req.LastName + " " + req.Username + " " + req.Bio

	result := s.txtClassifier.Classify(combined)

	s.log.Debug("profile classified",
		logger.Int64("user_id", req.UserID),
		logger.Bool("is_scam", result.IsScam),
		logger.Bool("is_porn", result.IsPorn),
		logger.Float64("confidence", result.Confidence),
	)

	writeJSON(w, http.StatusOK, ProfileResponse{
		IsScam:     result.IsScam,
		IsPorn:     result.IsPorn,
		Confidence: result.Confidence,
		Reason:     result.Reason,
	})
}

func (s *Server) HandleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"version": "go-native",
	})
}

// ── Helper ────────────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
