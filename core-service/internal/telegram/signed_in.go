package telegram

import (
	"context"
	"errors"
	"strings"
)

// ErrSignedOut is returned when Telegram no longer accepts a saved login.
var ErrSignedOut = errors.New("Telegram session expired; sign in again in Accounts")

// SignedIn asks Telegram whether this login is still accepted. An error
// means the question could not be answered, not that it was signed out.
func (a *Account) SignedIn(ctx context.Context) (bool, error) {
	status, err := a.client.Auth().Status(ctx)
	if err != nil {
		if IsSignedOutText(err.Error()) {
			return false, nil
		}
		return false, err
	}
	return status.Authorized && status.User != nil, nil
}

// IsSignedOutText recognises a lost login in an engine error message.
func IsSignedOutText(message string) bool {
	for _, code := range []string{ErrSignedOut.Error(), "AUTH_KEY_UNREGISTERED", "AUTH_KEY_INVALID", "AUTH_KEY_DUPLICATED", "SESSION_REVOKED", "SESSION_EXPIRED", "USER_DEACTIVATED"} {
		if strings.Contains(message, code) {
			return true
		}
	}
	return false
}
