// Package auth holds the small security building blocks: password hashing,
// session tokens, role levels and a login throttle.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

const (
	MinPassword = 8
	maxPassword = 72 // bcrypt only reads the first 72 bytes: refuse longer ones rather than silently cut them
)

var ErrPassword = errors.New("password must be 8 to 72 characters")

// HashPassword checks the length rules and returns a bcrypt hash.
func HashPassword(pw string) (string, error) {
	if utf8.RuneCountInString(pw) < MinPassword || len(pw) > maxPassword {
		return "", ErrPassword
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	return string(h), err
}

func CheckPassword(hash, pw string) bool {
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(pw)) == nil
}

// dummyHash lets a login for an UNKNOWN user take as long as a real one,
// so response time does not reveal which usernames exist.
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("not-a-real-password"), bcrypt.DefaultCost)

func BurnTime(pw string) { _ = bcrypt.CompareHashAndPassword(dummyHash, []byte(pw)) }

// NewToken returns a random session token and the hash that is stored.
// The token itself is shown to the user once and never stored.
func NewToken() (token, hash string) {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	token = "ses_" + hex.EncodeToString(b)
	return token, HashToken(token)
}

func HashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

// CSRFToken is derived from the session token, so a forged form from another
// site (which cannot read the cookie) cannot supply it.
func CSRFToken(sessionToken string) string {
	h := sha256.Sum256([]byte("csrf:" + sessionToken))
	return hex.EncodeToString(h[:16])
}

// Rank orders the roles; a higher rank can do everything a lower one can.
func Rank(role string) int {
	switch role {
	case store.RoleViewer:
		return 1
	case store.RoleEditor:
		return 2
	case store.RoleOwner:
		return 3
	case store.RoleAdmin:
		return 4
	}
	return 0
}

func Allows(have, need string) bool { return Rank(have) >= Rank(need) }

// ---- login throttle ----

// Limiter allows a few wrong passwords, then makes the caller wait.
type Limiter struct {
	mu     sync.Mutex
	max    int
	window time.Duration
	fails  map[string][]time.Time
	now    func() time.Time
}

func NewLimiter(max int, window time.Duration) *Limiter {
	return &Limiter{max: max, window: window, fails: map[string][]time.Time{}, now: time.Now}
}

func (l *Limiter) recent(key string) []time.Time {
	cut := l.now().Add(-l.window)
	kept := l.fails[key][:0]
	for _, t := range l.fails[key] {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = kept
	return kept
}

// Blocked reports whether the key is locked out, and for how long.
func (l *Limiter) Blocked(key string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	f := l.recent(key)
	if len(f) < l.max {
		return false, 0
	}
	return true, f[0].Add(l.window).Sub(l.now())
}

func (l *Limiter) Fail(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.recent(key)
	l.fails[key] = append(l.fails[key], l.now())
}

func (l *Limiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// Throttle is the pair of limiters shared by every way to log in (API and web),
// so switching doors does not reset the count.
type Throttle struct{ User, IP *Limiter }

func NewThrottle() *Throttle {
	return &Throttle{User: NewLimiter(5, 15*time.Minute), IP: NewLimiter(40, 15*time.Minute)}
}
