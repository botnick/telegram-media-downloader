package auth

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
)

// Passkeys of the admin. Like two-step sign-in they have a kv row of their
// own, out of reach of the settings API.
const passkeysKey = "passkeys"

type Passkey struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Host       string              `json:"host"` // a passkey belongs to one address
	Created    int64               `json:"created"`
	LastUsed   int64               `json:"lastUsed"`
	Credential webauthn.Credential `json:"credential"`
}

// Passkeys is the stored record. The user handle is the same for all of them.
type Passkeys struct {
	User []byte    `json:"user"`
	List []Passkey `json:"list"`
}

// For gives the ones made at an address.
func (p *Passkeys) For(host string) []webauthn.Credential {
	out := []webauthn.Credential{}
	for _, key := range p.List {
		if key.Host == host {
			out = append(out, key.Credential)
		}
	}
	return out
}

func (s ConfigStore) Passkeys(ctx context.Context) (*Passkeys, error) {
	var raw string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM kv WHERE key=?`, passkeysKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		out := &Passkeys{User: make([]byte, 32)}
		_, err = rand.Read(out.User)
		return out, err
	}
	if err != nil {
		return nil, fmt.Errorf("load passkeys: %w", err)
	}
	out := &Passkeys{}
	if err := json.Unmarshal([]byte(raw), out); err != nil || len(out.User) == 0 {
		return nil, errors.New("the record of the passkeys is damaged")
	}
	return out, nil
}

func (s ConfigStore) SavePasskeys(ctx context.Context, p *Passkeys) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at`, passkeysKey, string(raw), time.Now().UnixMilli())
	return err
}

// ForgetPasskeys removes all of them.
func (s ConfigStore) ForgetPasskeys(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM kv WHERE key=?`, passkeysKey)
	return err
}
