package auth

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"
)

// The SHA-1 rows of RFC 6238, appendix B, cut to six digits.
func TestCodeMatchesTheStandard(t *testing.T) {
	secret := secretEncoding.EncodeToString([]byte("12345678901234567890"))
	for at, want := range map[int64]string{59: "287082", 1111111109: "081804", 1111111111: "050471", 1234567890: "005924", 2000000000: "279037", 20000000000: "353130"} {
		if got, err := Code(secret, time.Unix(at, 0)); err != nil || got != want {
			t.Errorf("at %d: %s %v, want %s", at, got, err, want)
		}
	}
}

func TestACodeWorksOnceAndOnlyNearItsTime(t *testing.T) {
	secret, err := NewTwoStepSecret()
	if err != nil {
		t.Fatal(err)
	}
	record, now := &TwoStep{Secret: secret}, time.Unix(1_800_000_000, 0)
	code := func(offset time.Duration) string {
		c, err := Code(secret, now.Add(offset))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	for _, offset := range []time.Duration{-90 * time.Second, 90 * time.Second} {
		if ok, _ := record.Use(code(offset), now); ok {
			t.Fatalf("a code %v away was accepted", offset)
		}
	}
	spaced := code(-30 * time.Second)
	if ok, err := record.Use(spaced[:3]+" "+spaced[3:], now); !ok || err != nil {
		t.Fatalf("the code before: %v %v", ok, err)
	}
	if ok, err := record.Use(code(0), now); !ok || err != nil {
		t.Fatalf("the current code: %v %v", ok, err)
	}
	for _, offset := range []time.Duration{0, -30 * time.Second} {
		if ok, err := record.Use(code(offset), now); ok || !errors.Is(err, ErrCodeUsed) {
			t.Fatalf("used code at %v: %v %v", offset, ok, err)
		}
	}
	for _, input := range []string{"", "12345", "1234567", "abcdef"} {
		if ok, err := record.Use(input, now); ok || err != nil {
			t.Fatalf("%q: %v %v", input, ok, err)
		}
	}
}

func TestRecoveryCodesWorkOnce(t *testing.T) {
	record := &TwoStep{Secret: "AAAA"}
	codes, err := record.NewRecoveryCodes()
	if err != nil || len(codes) != RecoveryCodeCount {
		t.Fatal(codes, err)
	}
	for _, stored := range record.Recovery {
		for _, code := range codes {
			if strings.Contains(stored, strings.ReplaceAll(code, "-", "")) {
				t.Fatal("a readable code was stored")
			}
		}
	}
	typed := strings.ToLower(strings.ReplaceAll(codes[3], "-", " "))
	if ok, err := record.Use(typed, time.Now()); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if ok, _ := record.Use(codes[3], time.Now()); ok || len(record.Recovery) != RecoveryCodeCount-1 {
		t.Fatal("a recovery code worked twice")
	}
	if ok, _ := record.Use(codes[4], time.Now()); !ok {
		t.Fatal("another code stopped working")
	}
}

func TestTwoStepURI(t *testing.T) {
	u, err := url.Parse(TwoStepURI("ABC", "Telegram Downloader", "nas.local:3000"))
	if err != nil || u.Scheme != "otpauth" || u.Host != "totp" || u.Path != "/Telegram Downloader:nas.local:3000" || u.Query().Get("secret") != "ABC" || u.Query().Get("issuer") != "Telegram Downloader" || strings.Contains(u.String(), "+") {
		t.Fatal(u, err)
	}
}
