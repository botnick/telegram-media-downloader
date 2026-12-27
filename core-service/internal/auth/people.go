package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"
)

// RolePerson is somebody who sees chosen chats only. Their sessions are kept
// apart from the others: a server from before 3.65.0 does not know them and
// turns them away instead of taking them for a guest, who sees everything.
const RolePerson = "person"

// Person is somebody with access to some chats. They sign in with a code the
// server made; only its hash is kept.
type Person struct {
	ID       int64    `json:"id"`
	Name     string   `json:"name"`
	Chats    []string `json:"chats"`
	Download bool     `json:"download"` // may save the files, not only look
	Until    int64    `json:"until"`    // unix ms, 0 for no end
	Created  int64    `json:"created"`
	LastSeen int64    `json:"lastSeen"`
}

// Sees reports whether a chat is one of theirs.
func (p *Person) Sees(chat string) bool { return p != nil && slices.Contains(p.Chats, chat) }

// Codes have 80 random bits, written without letters that look alike.
var codeAlphabet = base32.NewEncoding("abcdefghjkmnpqrstvwxyz0123456789").WithPadding(base32.NoPadding)

const codeLetters = 16

func newCode() (string, error) {
	raw := make([]byte, codeLetters*5/8)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	c := codeAlphabet.EncodeToString(raw)
	return c[:4] + "-" + c[4:8] + "-" + c[8:12] + "-" + c[12:], nil
}

// plainCode takes a code as people type it; "" for what cannot be one.
func plainCode(typed string) string {
	plain := strings.ToLower(strings.Map(func(r rune) rune {
		switch r {
		case '-', ' ', '\t', '\n', '\r':
			return -1
		case 'o', 'O':
			return '0'
		case 'i', 'I', 'l', 'L':
			return '1'
		}
		return r
	}, typed))
	if len(plain) != codeLetters {
		return ""
	}
	if _, err := codeAlphabet.DecodeString(plain); err != nil {
		return ""
	}
	return plain
}

func codeHash(plain string) string {
	sum := sha256.Sum256([]byte("tgdl-person:" + plain))
	return hex.EncodeToString(sum[:])
}

const personColumns = `p.id,p.name,p.chats,p.download,p.until,p.created_at,p.last_seen`

func scanPerson(row interface{ Scan(...any) error }, more ...any) (*Person, error) {
	var p Person
	var chats string
	if err := row.Scan(append(more, &p.ID, &p.Name, &chats, &p.Download, &p.Until, &p.Created, &p.LastSeen)...); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(chats), &p.Chats); err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *SessionStore) People(ctx context.Context) ([]*Person, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+personColumns+` FROM tgdl_people p ORDER BY p.name COLLATE NOCASE,p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*Person{}
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AddPerson gives the code to sign in with; it cannot be asked for again.
func (s *SessionStore) AddPerson(ctx context.Context, p Person) (int64, string, error) {
	code, err := newCode()
	if err != nil {
		return 0, "", err
	}
	chats, err := json.Marshal(p.Chats)
	if err != nil {
		return 0, "", err
	}
	result, err := s.db.ExecContext(ctx, `INSERT INTO tgdl_people(name,code,chats,download,until,created_at) VALUES(?,?,?,?,?,?)`,
		p.Name, codeHash(plainCode(code)), string(chats), p.Download, p.Until, time.Now().UnixMilli())
	if err != nil {
		return 0, "", err
	}
	id, err := result.LastInsertId()
	return id, code, err
}

// ChangePerson applies at once, also where they are signed in already.
func (s *SessionStore) ChangePerson(ctx context.Context, p Person) error {
	chats, err := json.Marshal(p.Chats)
	if err != nil {
		return err
	}
	return found(s.db.ExecContext(ctx, `UPDATE tgdl_people SET name=?,chats=?,download=?,until=? WHERE id=?`, p.Name, string(chats), p.Download, p.Until, p.ID))
}

// NewPersonCode replaces the code and signs the person out everywhere.
func (s *SessionStore) NewPersonCode(ctx context.Context, id int64) (string, error) {
	code, err := newCode()
	if err != nil {
		return "", err
	}
	return code, s.alone(ctx, id, `UPDATE tgdl_people SET code=? WHERE id=?`, codeHash(plainCode(code)), id)
}

func (s *SessionStore) RemovePerson(ctx context.Context, id int64) error {
	return s.alone(ctx, id, `DELETE FROM tgdl_people WHERE id=?`, id)
}

// alone changes a person and ends their sessions, both or neither.
func (s *SessionStore) alone(ctx context.Context, id int64, change string, args ...any) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := found(tx.ExecContext(ctx, change, args...)); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM tgdl_person_sessions WHERE person_id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func found(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return sql.ErrNoRows
}

// PersonByCode gives nil for what is nobody's code (any more).
func (s *SessionStore) PersonByCode(ctx context.Context, typed string) (*Person, error) {
	plain := plainCode(typed)
	if plain == "" {
		return nil, nil
	}
	p, err := scanPerson(s.db.QueryRowContext(ctx, `SELECT `+personColumns+` FROM tgdl_people p WHERE p.code=? AND (p.until=0 OR p.until>?)`, codeHash(plain), time.Now().UnixMilli()))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

func (s *SessionStore) CreateForPerson(ctx context.Context, id int64, ttl time.Duration) (string, error) {
	token, err := newToken()
	if err != nil {
		return "", err
	}
	now := time.Now().UnixMilli()
	if _, err := s.db.ExecContext(ctx, `DELETE FROM tgdl_person_sessions WHERE expires_at<=?`, now); err != nil {
		return "", err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO tgdl_person_sessions(token,person_id,issued_at,expires_at) VALUES(?,?,?,?)`, token, id, now, now+ttl.Milliseconds())
	return token, err
}

// validatePerson reads the person with every request, so a change or the end
// of their access needs no signing out.
func (s *SessionStore) validatePerson(ctx context.Context, token string) (Session, error) {
	out := Session{Token: token, Role: RolePerson}
	now := time.Now().UnixMilli()
	p, err := scanPerson(s.db.QueryRowContext(ctx, `SELECT s.issued_at,s.expires_at,`+personColumns+` FROM tgdl_person_sessions s JOIN tgdl_people p ON p.id=s.person_id
		WHERE s.token=? AND s.expires_at>? AND (p.until=0 OR p.until>?)`, token, now, now), &out.IssuedAt, &out.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, errors.New("invalid session")
	}
	if err != nil {
		return Session{}, err
	}
	out.Person = p
	return out, nil
}

// PersonSeen notes when somebody was here, to about ten minutes.
func (s *SessionStore) PersonSeen(ctx context.Context, p *Person) error {
	now := time.Now().UnixMilli()
	if now-p.LastSeen < (10 * time.Minute).Milliseconds() {
		return nil
	}
	_, err := s.db.ExecContext(ctx, `UPDATE tgdl_people SET last_seen=? WHERE id=?`, now, p.ID)
	return err
}
