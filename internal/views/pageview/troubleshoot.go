package pageview

import (
	"github.com/projectbluefin/chairlift/internal/agentmode"
	"github.com/projectbluefin/chairlift/internal/views/updatepresent"
)

// GooseAction is what the Goose row's one button does.
type GooseAction int

const (
	// GooseNoAction shows the button insensitive: what the row names has to
	// happen elsewhere first (Agent Mode, a model) or cannot happen at all
	// (an unsupported architecture).
	GooseNoAction GooseAction = iota
	// GooseSetUp installs the missing packages.
	GooseSetUp
	// GooseLaunch starts a session.
	GooseLaunch
)

// Label is the button's text for the action.
func (a GooseAction) Label() string {
	if a == GooseSetUp {
		return "Set Up"
	}
	return GooseLaunchButtonLabel()
}

// GooseRowView is the Goose row's subtitle and button.
type GooseRowView struct {
	Subtitle string
	Action   GooseAction
}

// GooseRow decides the Goose row for a readiness state. Set Up is offered
// only for missing packages, because installing them is the one thing the
// row can do itself; Agent Mode and its model are the controls above it.
func GooseRow(state agentmode.State) GooseRowView {
	view := GooseRowView{Subtitle: state.Subtitle()}
	switch {
	case state.Ready():
		view.Action = GooseLaunch
	case state.CanSetUp():
		view.Action = GooseSetUp
	}
	return view
}

// GooseSetupFailure is the toast shown when Goose setup fails. Like the
// update sources' failures, it names the internet connection only when the
// error shows the network was the cause; a broken package dependency or a
// timeout is not a connection problem.
func GooseSetupFailure(err error) string {
	return "Couldn't set up Goose. " + updatepresent.FailureHint(err)
}

// GooseSetupToast reports a finished, live setup. Every step can succeed and
// still leave Goose blocked on Agent Mode, which the toast has to say rather
// than reporting a bare success.
func GooseSetupToast(state agentmode.State) string {
	if state.Ready() {
		return "Goose is ready."
	}
	return "Goose is installed. " + state.Subtitle()
}

// GooseLaunchToast reports a live launch that returned without error. It
// names what was observed, not that a window opened: on a host where Goose
// cannot draw (#544) its process still runs and holds the profile, and every
// later Launch is handed to that process, which must not look like nothing
// happened.
func GooseLaunchToast(result agentmode.LaunchResult) string {
	switch result {
	case agentmode.LaunchHandedOff:
		return "Goose is already running."
	case agentmode.LaunchStarting:
		return "Goose is starting…"
	default:
		return "Goose started."
	}
}

// TroubleshootGroupTitle titles the group holding the Goose row and the
// Ask Bluefin menu switch. Ask Bluefin is one path into this feature, not
// its name.
func TroubleshootGroupTitle() string { return "Troubleshooting" }

// TroubleshootGroupDescription names both places a session's questions go: the
// Agent Mode model and the Project Bluefin knowledge base, which is searched
// online.
func TroubleshootGroupDescription() string {
	return "Diagnose problems on this computer with Goose. Knowledge base searches go online."
}
