package pageview

import "github.com/projectbluefin/chairlift/internal/aistack"

func AgentModeGroupTitle() string {
	return "Local Agentic Runtime"
}

func AgentModeGroupDescription() string {
	return "Run models on this computer. Prompts are not saved."
}

func AgentModeRowTitle() string {
	return "Agent Mode"
}

// Readiness is observed, not inferred from installed software.
func AgentModeSubtitle(s aistack.State) string {
	switch s {
	case aistack.StateUnavailable:
		return "Agent Mode isn't available on this computer."
	case aistack.StateProvisioning:
		return "Checking…"
	case aistack.StateReady:
		return "Ready. Restart open apps to use it."
	case aistack.StateDegraded:
		return "Agent Mode isn't responding. Turn it off and on again."
	case aistack.StateDisabled:
		return "Off. Downloaded models are kept."
	default:
		return "Turn on to download and set up Agent Mode."
	}
}

func AgentModeWorkingSubtitle(enabling bool) string {
	if enabling {
		return "Setting up… The first time can take several minutes."
	}
	return "Turning off…"
}

// A failure may occur before or after the files changed. The view re-observes
// the actual state instead of claiming every failed disable is still running.
func AgentModeFailureToast(enabling bool) string {
	if enabling {
		return "Couldn't turn on Agent Mode. Try again."
	}
	return "Couldn't turn off Agent Mode. Try again."
}

func AgentModeActiveModelTitle() string {
	return "Active Model"
}

func AgentModeActiveModelSubtitle(modelRef string) string {
	if modelRef == "" {
		return "No model selected. Open Manage Models to choose one."
	}
	return modelRef
}

func AgentModeModelUnavailable(s aistack.State) string {
	if s == aistack.StateProvisioning {
		return "Waiting for Agent Mode…"
	}
	if s == aistack.StateDegraded {
		return "Available when Agent Mode is ready."
	}
	return "Turn on Agent Mode to see the current model."
}

func AgentModeNoModelsStoredSubtitle() string {
	return "No models downloaded. Open Manage Models to download one."
}

// AgentModeSelectFailedSubtitle is the model row's final text when
// ChairLift could not make the only downloaded model active by itself.
func AgentModeSelectFailedSubtitle() string {
	return "Couldn't select the model. Use Manage Models to pick one."
}

func GooseRowTitle() string {
	return "Goose"
}

func GooseLaunchButtonLabel() string {
	return "Launch"
}

func AskBluefinMenuRowTitle() string {
	return "Show Ask Bluefin in Menu"
}

func AskBluefinMenuRowSubtitle() string {
	return "Show Ask Bluefin in the top bar menu."
}

// AgentModeManageTitle titles the row that opens llmman's models page.
func AgentModeManageTitle() string { return "Manage Models" }

// AgentModeManageSubtitle says what the web UI is for.
func AgentModeManageSubtitle() string {
	return "Open the local model manager to download, remove, or chat with models."
}

// AgentModeManageLabel is the button that opens the models page.
func AgentModeManageLabel() string { return "Open" }
