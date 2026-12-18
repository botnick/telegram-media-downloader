package auth

import (
	"context"
	"testing"

	"golang.org/x/crypto/scrypt"

	"github.com/botnick/telegram-media-downloader/core-service/internal/store"
)

// legacyScryptHash is a hash made with the old default cost (N=2^14, p=1), as
// stored by earlier releases.
func legacyScryptHash(t *testing.T, password string) PasswordHash {
	t.Helper()
	salt := []byte("0123456789abcdef")
	key, err := scrypt.Key([]byte(password), salt, 1<<14, 8, 1, 64)
	if err != nil {
		t.Fatal(err)
	}
	return PasswordHash{Algo: "scrypt", Salt: salt, Hash: key, N: 1 << 14, R: 8, P: 1, KeyLen: 64}
}

func TestAdminHashNeedsUpgrade(t *testing.T) {
	fresh, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		config map[string]any
		want   bool
	}{
		{"old cost", map[string]any{"web": map[string]any{"passwordHash": legacyScryptHash(t, "correct horse").JSON()}}, true},
		{"current cost", map[string]any{"web": map[string]any{"passwordHash": fresh.JSON()}}, false},
		{"no web section", map[string]any{}, false},
		{"no hash yet", map[string]any{"web": map[string]any{}}, false},
		{"malformed hash", map[string]any{"web": map[string]any{"passwordHash": "invalid"}}, false},
	}
	for _, tc := range cases {
		if got := AdminHashNeedsUpgrade(tc.config); got != tc.want {
			t.Errorf("%s: AdminHashNeedsUpgrade = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestNewHashesUseTheCurrentCost(t *testing.T) {
	hash, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if hash.N != 1<<15 || hash.R != 8 || hash.P != 3 || hash.KeyLen != 64 {
		t.Fatalf("cost = N %d r %d p %d keylen %d", hash.N, hash.R, hash.P, hash.KeyLen)
	}
	if hash.NeedsRehash() {
		t.Fatal("a new hash should not need an upgrade")
	}
}

func TestLegacyScryptHashStillVerifiesAndLogsIn(t *testing.T) {
	legacy := legacyScryptHash(t, "correct horse")
	if !VerifyPassword("correct horse", legacy) || VerifyPassword("wrong", legacy) {
		t.Fatal("legacy hash no longer verifies")
	}
	db, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Writer.Close()
	defer db.Reader.Close()
	cs := ConfigStore{DB: db.Writer}
	if err = cs.Save(context.Background(), map[string]any{"web": map[string]any{"passwordHash": legacy.JSON()}}); err != nil {
		t.Fatal(err)
	}
	role, configured, err := cs.Login(context.Background(), "correct horse")
	if err != nil || !configured || role != "admin" {
		t.Fatalf("login = role %q configured %v err %v", role, configured, err)
	}
	role, _, err = cs.Login(context.Background(), "wrong")
	if err != nil || role != "" {
		t.Fatalf("wrong password accepted: role %q err %v", role, err)
	}
}

func TestSetAdminPasswordReplacesAnOldCostHash(t *testing.T) {
	db, err := store.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Writer.Close()
	defer db.Reader.Close()
	cs := ConfigStore{DB: db.Writer}
	if err = cs.Save(context.Background(), map[string]any{"web": map[string]any{"passwordHash": legacyScryptHash(t, "correct horse").JSON()}}); err != nil {
		t.Fatal(err)
	}
	config, err := cs.Load(context.Background())
	if err != nil || !AdminHashNeedsUpgrade(config) {
		t.Fatalf("fixture should need an upgrade: %v", err)
	}
	if err = cs.SetAdminPassword(context.Background(), "correct horse"); err != nil {
		t.Fatal(err)
	}
	config, err = cs.Load(context.Background())
	if err != nil || AdminHashNeedsUpgrade(config) {
		t.Fatalf("hash was not replaced: %v", err)
	}
	if role, _, err := cs.Login(context.Background(), "correct horse"); err != nil || role != "admin" {
		t.Fatalf("login after upgrade = %q %v", role, err)
	}
}
