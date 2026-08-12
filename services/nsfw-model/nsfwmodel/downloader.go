package nsfwmodel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	sharedcfg "github.com/mrjvadi/antispamV2/shared/config"
	"github.com/mrjvadi/antispamV2/shared/redact"
)

const defaultTelegramBase = "https://api.telegram.org"

// TelegramDownloader downloads files from Telegram using the Bot API.
type TelegramDownloader struct {
	botToken   string
	baseURL    string // overridable for tests
	httpClient *http.Client
	maxBytes   int64
}

func NewTelegramDownloader(botToken string, maxMB int) *TelegramDownloader {
	base := sharedcfg.Env("TELEGRAM_API_BASE", defaultTelegramBase)
	return newDownloader(base, botToken, maxMB)
}

// NewTelegramDownloaderWithBase creates a downloader with a custom base URL (for testing).
func NewTelegramDownloaderWithBase(baseURL, botToken string, maxMB int) *TelegramDownloader {
	return newDownloader(baseURL, botToken, maxMB)
}

func newDownloader(baseURL, botToken string, maxMB int) *TelegramDownloader {
	return &TelegramDownloader{
		botToken:   botToken,
		baseURL:    baseURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		maxBytes:   int64(maxMB) * 1024 * 1024,
	}
}

// Download resolves file_id → file_path → raw bytes.
func (d *TelegramDownloader) Download(ctx context.Context, fileID string) ([]byte, error) {
	filePath, fileSize, err := d.getFilePath(ctx, fileID)
	if err != nil {
		return nil, fmt.Errorf("getFile: %w", err)
	}

	if fileSize > d.maxBytes {
		return nil, fmt.Errorf("file too large: %d bytes (max %d)", fileSize, d.maxBytes)
	}

	url := fmt.Sprintf("%s/file/bot%s/%s", d.baseURL, d.botToken, filePath)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, err
	}

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return nil, redact.Err(fmt.Errorf("download: %w", err), d.botToken)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("download status %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, d.maxBytes))
	if err != nil {
		return nil, fmt.Errorf("read body: %w", err)
	}

	return data, nil
}

func (d *TelegramDownloader) getFilePath(ctx context.Context, fileID string) (path string, size int64, err error) {
	url := fmt.Sprintf("%s/bot%s/getFile?file_id=%s", d.baseURL, d.botToken, fileID)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return "", 0, err
	}

	resp, err := d.httpClient.Do(req)
	if err != nil {
		return "", 0, redact.Err(err, d.botToken)
	}
	defer resp.Body.Close()

	var result struct {
		OK     bool `json:"ok"`
		Result struct {
			FilePath string `json:"file_path"`
			FileSize int64  `json:"file_size"`
		} `json:"result"`
		Description string `json:"description"`
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&result); err != nil {
		return "", 0, err
	}

	if !result.OK {
		return "", 0, fmt.Errorf("telegram error: %s", result.Description)
	}

	return result.Result.FilePath, result.Result.FileSize, nil
}
