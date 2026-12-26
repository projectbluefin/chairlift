package livery

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func resetStartupDefault(t *testing.T) {
	t.Helper()
	original := startupDefault
	startupDefault = nil
	t.Cleanup(func() { startupDefault = original })
}

func TestWaitForPanelDefaultHoldsUntilStepFinishes(t *testing.T) {
	resetStartupDefault(t)
	release := make(chan struct{})
	StartPanelDefault(func() { <-release })

	short, cancelShort := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancelShort()
	if err := WaitForPanelDefault(short); !errors.Is(err, context.DeadlineExceeded) {
		close(release)
		t.Fatalf("WaitForPanelDefault while the startup step is running = %v, want %v", err, context.DeadlineExceeded)
	}

	close(release)
	long, cancelLong := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelLong()
	if err := WaitForPanelDefault(long); err != nil {
		t.Fatalf("WaitForPanelDefault after the startup step finished = %v, want nil", err)
	}
}

func TestWaitForPanelDefaultWithoutStep(t *testing.T) {
	resetStartupDefault(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := WaitForPanelDefault(ctx); err != nil {
		t.Fatalf("WaitForPanelDefault with no startup step = %v, want nil", err)
	}
}

// The page and main import GTK, so their own packages cannot be tested. This
// checks that both sides are wired and that the page waits before it loads.
func TestLiveryPageWaitsForPanelDefaultBeforeLoading(t *testing.T) {
	mainSource, err := os.ReadFile(filepath.Join("..", "..", "cmd", "chairlift", "main.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(mainSource), "livery.StartPanelDefault(") {
		t.Error("cmd/chairlift/main.go does not start the panel default through livery.StartPanelDefault")
	}
	page, err := os.ReadFile(filepath.Join("..", "views", "livery_page.go"))
	if err != nil {
		t.Fatal(err)
	}
	wait := strings.Index(string(page), "livery.WaitForPanelDefault(")
	load := strings.Index(string(page), "livery.Load(ctx)")
	if wait < 0 || load < 0 || wait > load {
		t.Errorf("internal/views/livery_page.go: WaitForPanelDefault at %d, Load at %d, want the wait first", wait, load)
	}
}
