package actionworker_test

import (
	"errors"
	"testing"

	"github.com/mrjvadi/antispamV2/services/action-worker/actionworker"
)

func TestClassifyTelegramError(t *testing.T) {
	tests := []struct {
		name        string
		code        int
		description string
		want        actionworker.ErrorClass
	}{
		{"rate limited", 429, "Too Many Requests: retry after 30", actionworker.ErrClassRateLimited},
		{"message already deleted", 400, "Bad Request: message to delete not found", actionworker.ErrClassAlreadyApplied},
		{"user already left", 400, "Bad Request: USER_NOT_PARTICIPANT", actionworker.ErrClassAlreadyApplied},
		{"missing rights", 400, "Bad Request: not enough rights to restrict/unrestrict chat member", actionworker.ErrClassPermission},
		{"forbidden", 403, "Forbidden: bot was kicked from the group chat", actionworker.ErrClassPermission},
		{"cannot restrict owner", 400, "Bad Request: can't restrict chat owner", actionworker.ErrClassPermanent},
		{"chat not found", 400, "Bad Request: chat not found", actionworker.ErrClassPermanent},
		{"unrecognized 400", 400, "Bad Request: something new telegram added", actionworker.ErrClassPermanent},
		{"server error", 500, "Internal Server Error", actionworker.ErrClassRetryable},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := actionworker.NewTelegramErrorForTest(tt.code, tt.description, 30)
			if got := actionworker.ClassifyTelegramError(err); got != tt.want {
				t.Errorf("ClassifyTelegramError(%d, %q): got %v, want %v", tt.code, tt.description, got, tt.want)
			}
		})
	}

	t.Run("non-telegram error defaults to retryable", func(t *testing.T) {
		if got := actionworker.ClassifyTelegramError(errors.New("boom")); got != actionworker.ErrClassRetryable {
			t.Errorf("got %v, want ErrClassRetryable", got)
		}
	})
}
