package auth

import (
	"testing"
	"time"
)

// RFC 6238, appendix B: secret "12345678901234567890", SHA-1, time 59 s -> 94287082 (8 digits), so 287082 in 6.
func TestTOTPRFCVector(t *testing.T) {
	secret := b32.EncodeToString([]byte("12345678901234567890"))
	got, err := totpCode(secret, 1)
	if err != nil || got != "287082" {
		t.Fatalf("got %q, %v; want 287082", got, err)
	}
	step, ok := VerifyTOTP(secret, "287082", time.Unix(59, 0))
	if !ok || step != 1 {
		t.Fatalf("a correct code must verify at its own time, got step %d ok %v", step, ok)
	}
	if _, ok := VerifyTOTP(secret, "287082", time.Unix(59+120, 0)); ok {
		t.Fatal("a code from two minutes ago must not verify")
	}
	if _, ok := VerifyTOTP(secret, "000000", time.Unix(59, 0)); ok {
		t.Fatal("a wrong code must not verify")
	}
	if _, ok := VerifyTOTP(secret, "28708", time.Unix(59, 0)); ok {
		t.Fatal("a short code must not verify")
	}
}

func TestNewSecretWorks(t *testing.T) {
	s := NewTOTPSecret()
	if len(s) < 32 {
		t.Fatalf("secret too short: %q", s)
	}
	now := time.Now()
	c, err := totpCode(s, now.Unix()/30)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := VerifyTOTP(s, c, now); !ok {
		t.Fatal("a code made from a new secret must verify")
	}
}
