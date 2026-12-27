package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Two-step sign-in: codes of an authenticator app (RFC 6238 with the values
// every app supports: SHA-1, 6 digits, 30 seconds) and one-time recovery
// codes. The record has its own kv row, so the settings API, which reads and
// writes the config row, can neither show nor lose it.
const (
	twoStepKey        = "two_step_login"
	codeSeconds       = 30
	codeSkew          = 1 // steps before and after, for clocks that differ
	RecoveryCodeCount = 10
	recoveryCodeLen   = 10
	// No 0/O, 1/I/L or U: these are read from paper.
	recoveryAlphabet = "23456789ABCDEFGHJKMNPQRSTVWXYZ"
)

var secretEncoding = base32.StdEncoding.WithPadding(base32.NoPadding)

// ErrCodeUsed is a code that was right but has been used before.
var ErrCodeUsed = errors.New("code already used")

// TwoStep is the stored state; a nil *TwoStep means two-step sign-in is off.
type TwoStep struct {
	Secret   string   `json:"secret"`
	Since    int64    `json:"since"`
	LastStep int64    `json:"lastStep"` // a code works once
	Recovery []string `json:"recovery"` // SHA-256 of the unused codes
}

func NewTwoStepSecret() (string, error) {
	var raw [20]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return secretEncoding.EncodeToString(raw[:]), nil
}

// TwoStepURI is what an authenticator app reads from the QR code.
func TwoStepURI(secret, issuer, account string) string {
	query := url.Values{"secret": {secret}, "issuer": {issuer}}
	// Some apps show a "+" instead of the space it stands for.
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) + "?" + strings.ReplaceAll(query.Encode(), "+", "%20")
}

func codeAt(secret []byte, step int64) string {
	var counter [8]byte
	binary.BigEndian.PutUint64(counter[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(counter[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	return fmt.Sprintf("%06d", (binary.BigEndian.Uint32(sum[offset:])&0x7fffffff)%1_000_000)
}

// Code gives the code of a secret at a time.
func Code(secret string, at time.Time) (string, error) {
	raw, err := secretEncoding.DecodeString(secret)
	if err != nil {
		return "", err
	}
	return codeAt(raw, at.Unix()/codeSeconds), nil
}

// NewRecoveryCodes replaces the stored codes and returns the readable ones,
// which exist nowhere else.
func (t *TwoStep) NewRecoveryCodes() ([]string, error) {
	codes, hashes := make([]string, 0, RecoveryCodeCount), make([]string, 0, RecoveryCodeCount)
	for len(codes) < RecoveryCodeCount {
		code := make([]byte, 0, recoveryCodeLen)
		for len(code) < recoveryCodeLen {
			var b [1]byte
			if _, err := rand.Read(b[:]); err != nil {
				return nil, err
			}
			// Drop the uneven rest, so every letter is equally likely.
			if int(b[0]) < 256/len(recoveryAlphabet)*len(recoveryAlphabet) {
				code = append(code, recoveryAlphabet[int(b[0])%len(recoveryAlphabet)])
			}
		}
		codes = append(codes, string(code[:recoveryCodeLen/2])+"-"+string(code[recoveryCodeLen/2:]))
		hashes = append(hashes, hashRecoveryCode(string(code)))
	}
	t.Recovery = hashes
	return codes, nil
}

func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}

// Use checks a code of the app or a recovery code and marks it as used; the
// caller stores the record before letting anyone in.
func (t *TwoStep) Use(input string, now time.Time) (bool, error) {
	code := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r >= '0' && r <= '9' || r >= 'A' && r <= 'Z':
			return r
		}
		return -1
	}, input)
	if len(code) == recoveryCodeLen {
		hash, found := hashRecoveryCode(code), -1
		for i, stored := range t.Recovery {
			if subtle.ConstantTimeCompare([]byte(stored), []byte(hash)) == 1 {
				found = i
			}
		}
		if found < 0 {
			return false, nil
		}
		t.Recovery = append(t.Recovery[:found:found], t.Recovery[found+1:]...)
		return true, nil
	}
	if len(code) != 6 {
		return false, nil
	}
	secret, err := secretEncoding.DecodeString(t.Secret)
	if err != nil {
		return false, fmt.Errorf("decode two-step secret: %w", err)
	}
	current, matched := now.Unix()/codeSeconds, int64(-1)
	for step := current - codeSkew; step <= current+codeSkew; step++ {
		if subtle.ConstantTimeCompare([]byte(codeAt(secret, step)), []byte(code)) == 1 {
			matched = step
		}
	}
	if matched < 0 {
		return false, nil
	}
	if matched <= t.LastStep {
		return false, ErrCodeUsed
	}
	t.LastStep = matched
	return true, nil
}

// TwoStep loads the record; nil when two-step sign-in is off. A record that
// cannot be read is an error, never "off".
func (s ConfigStore) TwoStep(ctx context.Context) (*TwoStep, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, twoStepKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load two-step sign-in: %w", err)
	}
	var record TwoStep
	if err := json.Unmarshal([]byte(raw), &record); err != nil || record.Secret == "" {
		return nil, errors.New("two-step sign-in record is damaged")
	}
	return &record, nil
}

// SaveTwoStep stores the record, or removes it when nil. With revoke, admin
// sessions end in the same step.
func (s ConfigStore) SaveTwoStep(ctx context.Context, record *TwoStep, revoke bool) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if record == nil {
		_, err = tx.ExecContext(ctx, `DELETE FROM kv WHERE key=?`, twoStepKey)
	} else {
		var raw []byte
		if raw, err = json.Marshal(record); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, twoStepKey, string(raw), time.Now().UnixMilli())
	}
	if err == nil && revoke {
		_, err = tx.ExecContext(ctx, `DELETE FROM web_sessions WHERE role='admin'`)
	}
	if err != nil {
		return err
	}
	return tx.Commit()
}
