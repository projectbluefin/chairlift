package progresslog

import (
	"encoding/xml"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// TestStagingHandlersRenderThroughTheBoundedSink is the CI-enforced half of
// the fix for issue #81. internal/views cannot host a test binary (puregotk
// panics resolving GTK and graphene at package init —
// docs/skills/gtk-headless-testing/SKILL.md), so the behavior that a reviewer
// would otherwise have to re-check by eye is asserted here against the source
// of the two staging handlers: every progress line must reach the UI through
// the coalescing, row-capping sink, and neither handler may go back to
// building a permanent action row inside a per-line main-thread callback.
func TestStagingHandlersRenderThroughTheBoundedSink(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	path := filepath.Join(filepath.Clean(filepath.Join(filepath.Dir(filename), "..")), "updates_page.go")

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(source)

	required := []string{
		// The sink is constructed from the shared retention cap, not from a
		// number spelled inline in the view.
		"progresslog.New(progresslog.DefaultLimit)",
		// Both staging handlers consume their channel through it.
		"newStageProgressSink(activityRow, logExpander, task).consume(progressCh)",
		// Every line also reaches the run's Activity entry, so the step
		// stays visible after leaving the Updates page (issue #734).
		"s.task.Working(event.Message)",
		// The expander is trimmed back to the window after every batch, so
		// its row count is bounded rather than merely its pending batch.
		"s.rows.TrimTo(s.lines.Limit(),",
		// And the user is told when the window hid older lines.
		"pageview.StagingLogSubtitle(",
	}
	for _, fragment := range required {
		if !strings.Contains(text, fragment) {
			t.Errorf("updates_page.go does not use %q", fragment)
		}
	}

	retired := []string{
		// The unbounded shape: a per-event loop variable captured into one
		// main-thread callback per event, each callback adding a row that is
		// never removed.
		"evt := event",
		"case bootc.EventMessage:",
		`logExpander.SetSubtitle("View output")`,
	}
	for _, fragment := range retired {
		if strings.Contains(text, fragment) {
			t.Errorf("updates_page.go still renders staging output unbounded: %q", fragment)
		}
	}

	// One definition and one construction for the bootc staging handler is
	// the whole expected inventory; another would mean a handler grew its own
	// copy of the loop.
	if got := strings.Count(text, "newStageProgressSink("); got != 2 {
		t.Errorf("updates_page.go mentions newStageProgressSink %d times, want 2 (one definition, one bootc staging call)", got)
	}
}

// TestStagingTitlesAreNotPangoMarkup is the CI-enforced half of the fix for
// issue #435. internal/views cannot host a test binary (puregotk panics
// resolving GTK and graphene at package init —
// docs/skills/gtk-headless-testing/SKILL.md), so the behavior a reviewer would
// otherwise re-check by eye is asserted here against the flush handler's
// source: every streamed line becomes a row title, and that title is command
// output, so the row must render it literally rather than let AdwActionRow
// parse it as Pango markup.
func TestStagingTitlesAreNotPangoMarkup(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	path := filepath.Join(filepath.Clean(filepath.Join(filepath.Dir(filename), "..")), "updates_page.go")

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(source)

	// The streamed line reaches the row title, and the row disables Pango
	// parsing before that title is set. Both must sit in the flush handler
	// that renders the batch, not merely appear somewhere in the file.
	if !strings.Contains(text, "msgRow.SetTitle(line.Text)") {
		t.Error("updates_page.go does not render a streamed line as a row title: the markup assertions below no longer cover the streamed text (issue #435)")
	}
	if !strings.Contains(text, "msgRow.SetUseMarkup(false)") {
		t.Error("updates_page.go renders streamed command output as a row title without SetUseMarkup(false): it is parsed as Pango markup (issue #435)")
	}

	// The same batch's last line also reaches the activity row's subtitle, and
	// AdwActionRow parses subtitles as Pango markup too, so that row must
	// disable markup where it is constructed.
	if !strings.Contains(text, "s.activityRow.SetSubtitle(batch.Lines[len(batch.Lines)-1].Text)") {
		t.Error("updates_page.go does not render the last streamed line as the activity row subtitle: the markup assertion below no longer covers the streamed text (issue #435)")
	}
	if !strings.Contains(text, "activityRow.SetUseMarkup(false)") {
		t.Error("updates_page.go renders streamed command output as the activity row subtitle without SetUseMarkup(false): it is parsed as Pango markup (issue #435)")
	}
}

// TestFeatureRowsAreNotPangoMarkup covers the optional features an image
// describes in its own feature files. AdwActionRow parses titles as Pango
// markup by default, so a description such as "Virtual machines & containers"
// would render empty.
func TestFeatureRowsAreNotPangoMarkup(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	path := filepath.Join(filepath.Dir(filename), "..", "features_page.go")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}

	_, row, found := strings.Cut(string(source), "presentation := pageview.Feature(feat.Name, feat.Description)")
	if !found {
		t.Fatal("features_page.go no longer builds feature rows from pageview.Feature: this check no longer covers anything")
	}
	beforeTitle, _, found := strings.Cut(row, "row.SetTitle(presentation.Title)")
	if !found {
		t.Fatal("features_page.go no longer sets the feature row title from the presentation: this check no longer covers anything")
	}
	if !strings.Contains(beforeTitle, "row.SetUseMarkup(false)") {
		t.Error("features_page.go must call SetUseMarkup(false) before setting a feature row title: the description is parsed as Pango markup")
	}
}

// TestErrorSubtitlesAreNotPangoMarkup is the CI-enforced half of the fix for
// issue #437. internal/views cannot host a test binary (puregotk panics
// resolving GTK and graphene at package init —
// docs/skills/gtk-headless-testing/SKILL.md), so the behavior a reviewer
// would otherwise have to re-check by eye is asserted here against the
// source: two error strings reach row and expander subtitles, and AdwActionRow
// and AdwExpanderRow parse subtitles as Pango markup by default, so the row
// and the expander must render that error text literally. The twin test for
// streamed stage/llmman output reaching row titles lives in this same file
// (TestStagingTitlesAreNotPangoMarkup).
func TestErrorSubtitlesAreNotPangoMarkup(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	path := filepath.Join(filepath.Clean(filepath.Join(filepath.Dir(filename), "..")), "updates_page.go")

	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	text := string(source)

	// Raw errors stay in the log: a failure subtitle is plain text a person
	// can act on, never a command's error string (which could also carry
	// '<' or '&' into Pango markup, issue #437).
	for _, retired := range []string{
		"row.SetSubtitle(err.Error())",
		`fmt.Sprintf("Could not verify staged update: %v", statusErr)`,
	} {
		if strings.Contains(text, retired) {
			t.Errorf("updates_page.go shows a raw error to the user again: %q", retired)
		}
	}
	// The stage expander's subtitle still carries the version string
	// bootc reports, so it must render literally.
	if !strings.Contains(text, "uh.bootcStageExpander.SetUseMarkup(false)") {
		t.Error("updates_page.go renders the stage expander subtitle without SetUseMarkup(false): it is parsed as Pango markup (issue #437)")
	}
}

var (
	preferencesGroupVar  = regexp.MustCompile(`(\w+) := adw\.NewPreferencesGroup\(\)`)
	literalGroupTextCall = regexp.MustCompile(`(\w+)\.Set(?:Title|Description)\("([^"]*)"\)`)
)

// TestLiteralGroupTextIsValidMarkup guards the headings written directly in
// the views. AdwPreferencesGroup always parses its title and description as
// Pango markup and, unlike a row, has no switch to turn that off, so a bare
// "&" in a literal fails to parse and the heading renders empty.
func TestLiteralGroupTextIsValidMarkup(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(filename), "..", "*.go"))
	if err != nil {
		t.Fatal(err)
	}

	checked := 0
	for _, path := range paths {
		source, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		text := string(source)
		groups := map[string]bool{}
		for _, match := range preferencesGroupVar.FindAllStringSubmatch(text, -1) {
			groups[match[1]] = true
		}
		for _, match := range literalGroupTextCall.FindAllStringSubmatch(text, -1) {
			if !groups[match[1]] {
				continue
			}
			checked++
			if err := parseMarkup(match[2]); err != nil {
				t.Errorf("%s: group text %q is not valid markup, so it renders empty: %v", filepath.Base(path), match[2], err)
			}
		}
	}
	if checked == 0 {
		t.Fatal("found no literal group text in internal/views: this check no longer covers anything")
	}
}

func parseMarkup(text string) error {
	decoder := xml.NewDecoder(strings.NewReader("<markup>" + text + "</markup>"))
	for {
		if _, err := decoder.Token(); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
	}
}

// TestConfiguredTaskTitlesAreNotPangoMarkup covers the maintenance tasks an
// administrator names in config.yml. AdwActionRow parses titles as Pango
// markup by default, so a title such as "Clean & tidy" would render empty.
func TestConfiguredTaskTitlesAreNotPangoMarkup(t *testing.T) {
	_, filename, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("runtime.Caller could not locate wiring_test.go")
	}
	path := filepath.Join(filepath.Dir(filename), "..", "maintenance_page.go")
	source, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(source), "row.SetUseMarkup(false)\n\t\trow.SetTitle(action.Title)") {
		t.Error("maintenance_page.go must call SetUseMarkup(false) before setting a configured task title")
	}
}
