package pageview

import (
	"github.com/projectbluefin/chairlift/internal/avatar"
)

// Profile Picture section text.
const (
	AvatarGroupTitle       = "Profile Picture"
	AvatarGroupDescription = "Shown on the login and lock screens."
	AvatarChooseLabel      = "Choose…"
	AvatarPickerTitle      = "Choose a Profile Picture"
	AvatarApplyLabel       = "Apply"
	AvatarPickerPrompt     = "Choose a dinosaur."
)

// AvatarCurrentRow describes the page row for the picture the account
// already has. applied is the catalog entry this session set, if any: the
// account stores a picture, not which dinosaur it was, so after a restart
// the row can only say whether a picture exists.
func AvatarCurrentRow(hasPicture bool, applied *avatar.Avatar) Row {
	switch {
	case applied != nil:
		return AvatarEntryRow(*applied)
	case hasPicture:
		return Row{Title: "Current Picture", Subtitle: "Choose a dinosaur to replace it."}
	default:
		return Row{Title: "No Picture Set", Subtitle: "Choose a dinosaur from Project Bluefin artwork."}
	}
}

// AvatarEntryRow is one catalog entry: the character's name and its species.
func AvatarEntryRow(entry avatar.Avatar) Row {
	return Row{Title: entry.CommonName, Subtitle: entry.Species}
}

// AvatarApplyEnabled decides whether the chooser's Apply button is offered.
// It needs the previewed entry's artwork loaded, and no apply already in
// flight: an apply that finishes after the user picked another entry, whose
// preview has not landed, must not leave Apply sensitive with nothing for it
// to set.
func AvatarApplyEnabled(applying, hasArtwork bool) bool {
	return !applying && hasArtwork
}

// AvatarPreviewFailed is the chooser's banner when the bundled preview could
// not be loaded. Nothing was applied, so it says so.
func AvatarPreviewFailed(entry avatar.Avatar) string {
	return "Couldn't preview " + entry.CommonName + ". Your picture wasn't changed."
}

// AvatarApplyFailed is the chooser's banner when the artwork could not be set
// on the account.
func AvatarApplyFailed(entry avatar.Avatar) string {
	return "Couldn't set " + entry.CommonName + ". Your picture wasn't changed."
}

// AvatarApplied is the toast after a dispatch returned without error. Only
// the bus route changes the running session; the face-file fallback is read
// after the person logs out and back in, and a dry run changed nothing.
func AvatarApplied(route avatar.Route, entry avatar.Avatar) string {
	switch route {
	case avatar.RouteBusctl:
		return "Profile picture set to " + entry.CommonName + "."
	case avatar.RouteFaceFile:
		return "Profile picture set to " + entry.CommonName + ". Log out and back in to apply."
	default:
		return "[DRY-RUN] Preview: profile picture would be set to " + entry.CommonName + " — no changes made"
	}
}
