package actionworker_test

import (
	"testing"

	"github.com/mrjvadi/antispamV2/services/action-worker/actionworker"
	"github.com/mrjvadi/antispamV2/shared/models"
)

func TestIdempotencyKeyFor(t *testing.T) {
	t.Run("explicit key wins", func(t *testing.T) {
		req := models.ActionRequest{GroupID: 1, UserID: 2, MessageID: 3, Action: models.ActionBan, IdempotencyKey: "custom"}
		if got := actionworker.IdempotencyKeyFor(req); got != "custom" {
			t.Errorf("got %q, want %q", got, "custom")
		}
	})

	t.Run("global action keys on user+action", func(t *testing.T) {
		req := models.ActionRequest{UserID: 42, Action: models.ActionGlobalBan, Global: true}
		got := actionworker.IdempotencyKeyFor(req)
		want := "global:42:global_ban"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("message-scoped action keys on group+message+action", func(t *testing.T) {
		req := models.ActionRequest{GroupID: -100, MessageID: 55, Action: models.ActionDelete}
		got := actionworker.IdempotencyKeyFor(req)
		want := "-100:55:delete"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("user-scoped action with no message keys on group+user+action", func(t *testing.T) {
		req := models.ActionRequest{GroupID: -100, UserID: 7, Action: models.ActionBan}
		got := actionworker.IdempotencyKeyFor(req)
		want := "-100:7:ban"
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("different messages produce different keys", func(t *testing.T) {
		a := actionworker.IdempotencyKeyFor(models.ActionRequest{GroupID: -100, MessageID: 1, Action: models.ActionDelete})
		b := actionworker.IdempotencyKeyFor(models.ActionRequest{GroupID: -100, MessageID: 2, Action: models.ActionDelete})
		if a == b {
			t.Errorf("expected different keys for different messages, got %q for both", a)
		}
	})
}
