package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

// Two-factor sign-in with time-based one-time codes (RFC 6238), the kind
// Google Authenticator, Microsoft Authenticator, Aegis and 1Password produce.

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret makes a random secret to give to an authenticator app.
func NewTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic("no randomness: " + err.Error())
	}
	return b32.EncodeToString(b)
}

func totpCode(secret string, step int64) (string, error) {
	key, err := b32.DecodeString(strings.ToUpper(strings.ReplaceAll(secret, " ", "")))
	if err != nil {
		return "", err
	}
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	h := hmac.New(sha1.New, key)
	h.Write(msg[:])
	sum := h.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := (uint32(sum[off]&0x7f)<<24 | uint32(sum[off+1])<<16 | uint32(sum[off+2])<<8 | uint32(sum[off+3])) % 1000000
	return fmt.Sprintf("%06d", v), nil
}

// VerifyTOTP checks a 6-digit code, allowing one 30-second step either way for clock drift.
// It returns the step that matched, which the caller must record so a code works only once.
func VerifyTOTP(secret, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	cur := now.Unix() / 30
	for _, d := range []int64{0, -1, 1} {
		want, err := totpCode(secret, cur+d)
		if err != nil {
			return 0, false
		}
		if hmac.Equal([]byte(want), []byte(code)) {
			return cur + d, true
		}
	}
	return 0, false
}

// TOTPURI is what an authenticator app reads (usually from a QR code) to add the account.
func TOTPURI(issuer, account, secret string) string {
	return "otpauth://totp/" + url.PathEscape(issuer) + ":" + url.PathEscape(account) +
		"?secret=" + secret + "&issuer=" + url.QueryEscape(issuer) + "&algorithm=SHA1&digits=6&period=30"
}

// SecondFactor checks the code if this person has set up two-factor sign-in.
// required says whether they use it; ok says whether the code was accepted.
// If the check itself cannot be done, it fails closed.
func SecondFactor(ctx context.Context, st *store.Store, userID int64, code string) (required, ok bool) {
	sec, err := st.UserSecurity(ctx, userID)
	if err != nil {
		return true, false
	}
	if !sec.TOTPEnabled {
		return false, true
	}
	step, good := VerifyTOTP(sec.TOTPSecret, code, time.Now())
	if !good {
		return true, false
	}
	accepted, err := st.AcceptTOTPStep(ctx, userID, step)
	return true, err == nil && accepted
}
