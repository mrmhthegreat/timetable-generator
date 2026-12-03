package auth

import (
	"strings"
	"testing"
	"time"

	"github.com/mrmhthegreat/timetable-generator/internal/store"
)

func TestPasswords(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil || h == "correct horse" {
		t.Fatal(err)
	}
	if !CheckPassword(h, "correct horse") || CheckPassword(h, "Correct horse") || CheckPassword("garbage", "x") {
		t.Fatal("password check wrong")
	}
	for _, bad := range []string{"", "short", "1234567", strings.Repeat("x", 73)} {
		if _, err := HashPassword(bad); err == nil {
			t.Fatalf("%q should be refused", bad)
		}
	}
	if _, err := HashPassword(strings.Repeat("x", 72)); err != nil {
		t.Fatal("72 characters is fine")
	}
	if _, err := HashPassword("pässwörd1"); err != nil {
		t.Fatal("non-ASCII passwords are fine")
	}
}

func TestTokens(t *testing.T) {
	a, ah := NewToken()
	b, _ := NewToken()
	if a == b || !strings.HasPrefix(a, "ses_") || len(a) < 60 {
		t.Fatal("tokens must be long, random and recognisable")
	}
	if HashToken(a) != ah || ah == a {
		t.Fatal("only the hash is stored")
	}
	if CSRFToken(a) == CSRFToken(b) || CSRFToken(a) != CSRFToken(a) || CSRFToken(a) == ah {
		t.Fatal("csrf token must be stable per session, different across sessions")
	}
}

func TestRoles(t *testing.T) {
	if !Allows(store.RoleOwner, store.RoleEditor) || !Allows(store.RoleViewer, store.RoleViewer) || Allows(store.RoleViewer, store.RoleEditor) ||
		!Allows(store.RoleAdmin, store.RoleOwner) || Allows(store.RoleEditor, store.RoleOwner) || Allows("", store.RoleViewer) || Allows("nonsense", store.RoleViewer) {
		t.Fatal("role ordering wrong")
	}
}

func TestLimiter(t *testing.T) {
	l := NewLimiter(3, time.Minute)
	clock := time.Now()
	l.now = func() time.Time { return clock }
	for i := 0; i < 2; i++ {
		l.Fail("a")
	}
	if b, _ := l.Blocked("a"); b {
		t.Fatal("2 failures are still allowed")
	}
	l.Fail("a")
	if b, wait := l.Blocked("a"); !b || wait <= 0 || wait > time.Minute {
		t.Fatalf("3 failures lock: %v %v", b, wait)
	}
	if b, _ := l.Blocked("someone-else"); b {
		t.Fatal("other keys are unaffected")
	}
	clock = clock.Add(61 * time.Second)
	if b, _ := l.Blocked("a"); b {
		t.Fatal("the lock ends after the window")
	}
	l.Fail("a")
	l.Fail("a")
	l.Fail("a")
	l.Reset("a")
	if b, _ := l.Blocked("a"); b {
		t.Fatal("a successful login resets the count")
	}
}
