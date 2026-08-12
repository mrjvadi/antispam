// Package redact provides small helpers for stripping secret values out of
// error messages before they're logged or serialized — errors from Go's
// net/http/net/url stack embed the full request URL verbatim on transport
// failures, which is a problem when that URL contains a credential (as every
// Telegram Bot API request does).
package redact

import "strings"

// Err returns err with every occurrence of secret replaced by "***" in its
// message. Returns err unchanged if err is nil or secret is empty (so it's
// always safe to call unconditionally).
func Err(err error, secret string) error {
	if err == nil || secret == "" {
		return err
	}
	return errString{strings.ReplaceAll(err.Error(), secret, "***")}
}

type errString struct{ s string }

func (e errString) Error() string { return e.s }
