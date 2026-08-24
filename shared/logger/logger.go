// Package logger provides a lightweight structured logger backed by the
// standard library's log/slog (Go 1.21+). Zero external dependencies.
package logger

import (
	"context"
	"io"
	"log/slog"
	"os"
	"strings"
)

// Logger wraps slog.Logger and exposes a zap-compatible API so all existing
// call sites (Info/Warn/Error/Debug/Fatal) compile without changes.
type Logger struct {
	sl *slog.Logger
}

// Field is a key-value pair for structured logging.
type Field struct {
	Key string
	Val any
}

// New creates a production JSON logger writing to stdout.
func New(level string) *Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn", "warning":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}

	h := slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl})
	return &Logger{sl: slog.New(h)}
}

// Nop returns a logger that discards all output (used in tests).
//
// The sink MUST be io.Discard, not a file. This previously read
// os.NewFile(0, os.DevNull), which does not open /dev/null — it wraps
// **file descriptor 0, stdin**, and merely names it "/dev/null". Every
// call produced a new *os.File owning fd 0, and os.NewFile sets a
// finalizer that closes the fd when the File is collected. So a GC at
// any point would close fd 0, the kernel would hand fd number 0 to the
// next socket opened, and the next collected Nop() logger would close
// that socket out from under whoever owned it.
//
// The symptom was random, unattributable connection failures across the
// test suite ("connect: bad file descriptor", "connection reset by
// peer") landing on a different test on every run — action-worker failed
// 3 runs out of 3, never twice on the same test, while each of those
// tests passed in isolation. Reproduced directly: 200 os.NewFile(0, ...)
// plus a GC takes down the process with "runtime: epollwait on fd 0
// failed with 9 / fatal error: runtime: netpoll failed", because the
// runtime's own epoll descriptor gets reallocated into the closed fd 0.
//
// Only tests call Nop(), so production was never exposed — but an
// unreliable suite is exactly how a real bug gets waved through as
// "flaky, environmental."
func Nop() *Logger {
	h := slog.NewJSONHandler(io.Discard, &slog.HandlerOptions{Level: slog.LevelError + 100})
	return &Logger{sl: slog.New(h)}
}

// ── Field constructors (mirrors zap API) ──────────────────────────────────────

func String(key, val string) Field           { return Field{key, val} }
func Int(key string, val int) Field          { return Field{key, val} }
func Int64(key string, val int64) Field      { return Field{key, val} }
func Float64(key string, val float64) Field  { return Field{key, val} }
func Bool(key string, val bool) Field        { return Field{key, val} }
func Error(err error) Field                  { return Field{"error", err} }
func Any(key string, val any) Field          { return Field{key, val} }
func Strings(key string, val []string) Field { return Field{key, val} }

func Duration(key string, val interface{ String() string }) Field {
	return Field{key, val.String()}
}

// ── Log methods ───────────────────────────────────────────────────────────────

func (l *Logger) Debug(msg string, fields ...Field) {
	l.sl.Debug(msg, toAttrs(fields)...)
}

func (l *Logger) Info(msg string, fields ...Field) {
	l.sl.Info(msg, toAttrs(fields)...)
}

func (l *Logger) Warn(msg string, fields ...Field) {
	l.sl.Warn(msg, toAttrs(fields)...)
}

func (l *Logger) Error(msg string, fields ...Field) {
	l.sl.Error(msg, toAttrs(fields)...)
}

func (l *Logger) Fatal(msg string, fields ...Field) {
	l.sl.Error("[FATAL] "+msg, toAttrs(fields)...)
	os.Exit(1)
}

// With returns a child logger with permanently attached fields.
func (l *Logger) With(fields ...Field) *Logger {
	return &Logger{sl: l.sl.With(toAttrs(fields)...)}
}

// WithContext returns a child logger — context support hook for future use.
func (l *Logger) WithContext(_ context.Context) *Logger { return l }

// Sync is a no-op to maintain API compatibility with zap.
func (l *Logger) Sync() error { return nil }

// ── Helpers ───────────────────────────────────────────────────────────────────

func toAttrs(fields []Field) []any {
	attrs := make([]any, 0, len(fields)*2)
	for _, f := range fields {
		attrs = append(attrs, f.Key, f.Val)
	}
	return attrs
}
