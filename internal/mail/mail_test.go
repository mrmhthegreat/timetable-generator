package mail

import (
	"strings"
	"testing"
)

func TestBuildMessageStopsHeaderInjection(t *testing.T) {
	msg := string(buildMessage("Timetable <t@example.edu>", "a@example.edu", "Reset\r\nBcc: evil@example.com", "Hello\nWorld"))
	head := strings.SplitN(msg, "\r\n\r\n", 2)[0]
	for _, line := range strings.Split(head, "\r\n") {
		if strings.HasPrefix(line, "Bcc:") {
			t.Fatalf("an injected header got through:\n%s", head)
		}
	}
	if !strings.Contains(msg, "Hello\r\nWorld") {
		t.Fatalf("body line breaks must be CRLF: %q", msg)
	}
}
