package sessionlog

import (
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/outputtail"
)

func TestRecentMessages(t *testing.T) {
	messages := tail{data: outputtail.New(maxBytes)}
	for _, part := range []string{"old", strings.Repeat("x", maxBytes), "new"} {
		if n, err := messages.Write([]byte(part)); n != len(part) || err != nil {
			t.Fatalf("Write returned %d, %v", n, err)
		}
	}
	if got := messages.Snapshot(); len(got) != maxBytes || !strings.HasSuffix(got, "new") || strings.Contains(got, "old") {
		t.Fatal("expected only the most recent messages")
	}
}

func TestPlainText(t *testing.T) {
	messages := tail{data: outputtail.New(maxBytes)}
	if _, err := messages.Write([]byte("bad\x00\xff<details>")); err != nil {
		t.Fatal(err)
	}
	if got := messages.Snapshot(); got != "bad��<details>" {
		t.Fatalf("unexpected text %q", got)
	}
}
