// Package sessionlog keeps the most recent application messages in memory.
package sessionlog

import (
	"strings"
	"sync"

	"github.com/projectbluefin/chairlift/internal/outputtail"
)

const maxBytes = 64 * 1024

type tail struct {
	mu   sync.Mutex
	data *outputtail.Writer
}

// Recent receives the same messages as the application's regular log.
var Recent = tail{data: outputtail.New(maxBytes)}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.data.Write(p)
}

// Snapshot returns plain text suitable for GTK even when a command emits
// invalid UTF-8 or the byte limit cuts through a character.
func (t *tail) Snapshot() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.ToValidUTF8(strings.ReplaceAll(t.data.String(), "\x00", "�"), "�")
}
