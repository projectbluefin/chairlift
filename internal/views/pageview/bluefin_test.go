package pageview

import (
	"errors"
	"strings"
	"testing"

	"github.com/projectbluefin/chairlift/internal/devtools"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
)

func TestShowGamingAndChannelGroupsHideBazzite(t *testing.T) {
	tests := []struct {
		variant imageinfo.Variant
		want    bool
	}{
		{imageinfo.VariantBazzite, false},
		{imageinfo.VariantBluefin, true},
		{imageinfo.VariantBluefinLTS, true},
		{imageinfo.VariantDakota, true},
		{imageinfo.VariantUnknown, true},
	}
	for _, tc := range tests {
		if got := ShowGamingGroup(tc.variant); got != tc.want {
			t.Errorf("ShowGamingGroup(%q) = %v, want %v", tc.variant, got, tc.want)
		}
		if got := ShowChannelGroup(tc.variant); got != tc.want {
			t.Errorf("ShowChannelGroup(%q) = %v, want %v", tc.variant, got, tc.want)
		}
	}
}

// The switch replaces the operating system, so no state may leave that
// unsaid, and none may leak the tag the machine happens to run.
func TestChannelRowExplainsEveryState(t *testing.T) {
	tests := []struct {
		name       string
		onTesting  bool
		switchable bool
		wantHas    string
	}{
		{name: "on stable, switchable", switchable: true, wantHas: "less testing"},
		{name: "on testing, switchable", onTesting: true, switchable: true, wantHas: "less-tested"},
		{name: "nothing to switch to", wantHas: "Not available"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			row := ChannelRow(test.onTesting, test.switchable)
			if row.Title != "Get Updates Early" {
				t.Errorf("ChannelRow().Title = %q, want %q", row.Title, "Get Updates Early")
			}
			if !strings.Contains(row.Subtitle, test.wantHas) {
				t.Errorf("ChannelRow().Subtitle = %q, want it to contain %q", row.Subtitle, test.wantHas)
			}
		})
	}
}

// Both switchable states change the running operating system and need a
// restart. A row that offered the choice without saying so would be asking
// for a decision on incomplete information. (The Advanced group's
// description states the operating system is replaced.)
func TestSwitchableChannelRowsDiscloseTheConsequence(t *testing.T) {
	for _, onTesting := range []bool{true, false} {
		row := ChannelRow(onTesting, true)
		if !strings.Contains(strings.ToLower(row.Subtitle), "restart") {
			t.Errorf("ChannelRow(%v, true).Subtitle = %q, want it to mention a restart", onTesting, row.Subtitle)
		}
	}
	if inert := ChannelRow(false, false); strings.Contains(inert.Subtitle, "restart") {
		t.Errorf("the inert subtitle %q should not mention a restart", inert.Subtitle)
	}
}

// The switch only downloads the replacement; the running system is
// unchanged until reboot. No result subtitle may imply otherwise.
func TestChannelSwitchResultAlwaysAsksForARestart(t *testing.T) {
	for _, toTesting := range []bool{true, false} {
		got := ChannelSwitchResultSubtitle(toTesting)
		if !strings.Contains(strings.ToLower(got), "restart") {
			t.Errorf("ChannelSwitchResultSubtitle(%v) = %q, want it to ask for a restart", toTesting, got)
		}
	}
	if ChannelSwitchResultSubtitle(true) == ChannelSwitchResultSubtitle(false) {
		t.Error("ChannelSwitchResultSubtitle does not distinguish the two directions")
	}
}

func TestChannelSameBuildSubtitle(t *testing.T) {
	testingMsg := ChannelSameBuildSubtitle(true)
	if testingMsg != "Already on the same version as tested updates. You can switch back once a newer build is available." {
		t.Errorf("ChannelSameBuildSubtitle(true) = %q", testingMsg)
	}
	stableMsg := ChannelSameBuildSubtitle(false)
	if stableMsg != "Early updates are currently on the same version you're running. Try again once a newer build is available." {
		t.Errorf("ChannelSameBuildSubtitle(false) = %q", stableMsg)
	}
}

func TestResolveChannelSameBuild(t *testing.T) {
	tests := []struct {
		name string
		in   ChannelSameBuildInput
		want ChannelSameBuildState
	}{
		{
			name: "same build disables switch and explains why",
			in: ChannelSameBuildInput{
				WasSame:      false,
				Same:         true,
				OnTesting:    true,
				Switchable:   true,
				StagedLoaded: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    true,
				UpdateSwitch:    true,
				SwitchSensitive: false,
				UpdateRow:       true,
				RowActivatable:  false,
				RowSubtitle:     ChannelSameBuildSubtitle(true),
			},
		},
		{
			name: "same build preserves pending image row subtitle",
			in: ChannelSameBuildInput{
				WasSame:         false,
				Same:            true,
				OnTesting:       false,
				Switchable:      true,
				StagedLoaded:    true,
				HasPendingImage: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    true,
				UpdateSwitch:    true,
				SwitchSensitive: false,
				UpdateRow:       false,
			},
		},
		{
			name: "channels diverge after being same re-enables switch on testing",
			in: ChannelSameBuildInput{
				WasSame:      true,
				Same:         false,
				TargetDigest: "sha256:newer",
				OnTesting:    true,
				Switchable:   true,
				StagedLoaded: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    false,
				UpdateSwitch:    true,
				SwitchSensitive: true,
				UpdateRow:       true,
				RowActivatable:  true,
				RowSubtitle:     ChannelRow(true, true).Subtitle,
			},
		},
		{
			name: "channels diverge after being same re-enables switch on stable",
			in: ChannelSameBuildInput{
				WasSame:      true,
				Same:         false,
				TargetDigest: "sha256:newer",
				OnTesting:    false,
				Switchable:   true,
				StagedLoaded: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    false,
				UpdateSwitch:    true,
				SwitchSensitive: true,
				UpdateRow:       true,
				RowActivatable:  true,
				RowSubtitle:     ChannelRow(false, true).Subtitle,
			},
		},
		{
			name: "flag set by refusal keeps switch disabled while target digest is unchanged",
			in: ChannelSameBuildInput{
				WasSame:         true,
				Same:            false,
				RefusedByHelper: true,
				RefusedDigest:   "sha256:repushed",
				TargetDigest:    "sha256:repushed",
				OnTesting:       false,
				Switchable:      true,
				StagedLoaded:    true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    true,
				RefusedByHelper: true,
				RefusedDigest:   "sha256:repushed",
				UpdateSwitch:    true,
				SwitchSensitive: false,
				UpdateRow:       true,
				RowActivatable:  false,
				RowSubtitle:     ChannelSameBuildSubtitle(false),
			},
		},
		{
			name: "flag set by refusal re-enables switch once target digest changes",
			in: ChannelSameBuildInput{
				WasSame:         true,
				Same:            false,
				RefusedByHelper: true,
				RefusedDigest:   "sha256:repushed",
				TargetDigest:    "sha256:newer",
				OnTesting:       false,
				Switchable:      true,
				StagedLoaded:    true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    false,
				UpdateSwitch:    true,
				SwitchSensitive: true,
				UpdateRow:       true,
				RowActivatable:  true,
				RowSubtitle:     ChannelRow(false, true).Subtitle,
			},
		},
		{
			name: "flag set by refusal with unknown digest stays locked",
			in: ChannelSameBuildInput{
				WasSame:         true,
				Same:            false,
				RefusedByHelper: true,
				RefusedDigest:   "",
				TargetDigest:    "sha256:anything",
				OnTesting:       true,
				Switchable:      true,
				StagedLoaded:    true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    true,
				RefusedByHelper: true,
				RefusedDigest:   "",
				UpdateSwitch:    true,
				SwitchSensitive: false,
				UpdateRow:       true,
				RowActivatable:  false,
				RowSubtitle:     ChannelSameBuildSubtitle(true),
			},
		},
		{
			name: "flag set by refusal stays locked when re-check digest is empty",
			in: ChannelSameBuildInput{
				WasSame:         true,
				Same:            false,
				RefusedByHelper: true,
				RefusedDigest:   "sha256:repushed",
				TargetDigest:    "",
				OnTesting:       true,
				Switchable:      true,
				StagedLoaded:    true,
			},
			want: ChannelSameBuildState{
				SameAsBooted:    true,
				RefusedByHelper: true,
				RefusedDigest:   "sha256:repushed",
				UpdateSwitch:    true,
				SwitchSensitive: false,
				UpdateRow:       true,
				RowActivatable:  false,
				RowSubtitle:     ChannelSameBuildSubtitle(true),
			},
		},
		{
			name: "channels diverge with pending image clears flag without re-enabling",
			in: ChannelSameBuildInput{
				WasSame:         true,
				Same:            false,
				OnTesting:       true,
				Switchable:      true,
				StagedLoaded:    true,
				HasPendingImage: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted: false,
			},
		},
		{
			name: "channels diverge before initial staged check settles preserves fail-closed row",
			in: ChannelSameBuildInput{
				WasSame:      true,
				Same:         false,
				OnTesting:    false,
				Switchable:   true,
				StagedLoaded: false,
			},
			want: ChannelSameBuildState{
				SameAsBooted: false,
			},
		},
		{
			name: "channels still differ leaves row untouched",
			in: ChannelSameBuildInput{
				WasSame:      false,
				Same:         false,
				OnTesting:    false,
				Switchable:   true,
				StagedLoaded: true,
			},
			want: ChannelSameBuildState{
				SameAsBooted: false,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ResolveChannelSameBuild(tc.in)
			if got != tc.want {
				t.Errorf("ResolveChannelSameBuild(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

// A same-content channel switch leaves the host on the updates it already
// got. The toast must say so, in the row's own words, or the user reads
// "already on this content" as "the switch worked" (#993).
func TestChannelSwitchSameContentToastNamesTheUpdatesStillOn(t *testing.T) {
	for _, test := range []struct {
		stillOnTesting bool
		want           string
	}{
		{false, "tested updates"},
		{true, "early updates"},
	} {
		got := ChannelSwitchSameContentToast(test.stillOnTesting)
		if !strings.Contains(got, test.want) {
			t.Errorf("ChannelSwitchSameContentToast(%v) = %q, want %q", test.stillOnTesting, got, test.want)
		}
		for _, tag := range []string{"stable", "testing"} {
			if strings.Contains(got, tag) {
				t.Errorf("ChannelSwitchSameContentToast(%v) = %q, want the row's words, not the raw tag %q", test.stillOnTesting, got, tag)
			}
		}
		if strings.Contains(strings.ToLower(got), "restart") {
			t.Errorf("toast %q promises a restart for a switch that staged nothing", got)
		}
	}

	imageToast := SameContentSwitchToast("Game Mode")
	if !strings.Contains(imageToast, "Game Mode") || strings.Contains(strings.ToLower(imageToast), "restart") {
		t.Errorf("SameContentSwitchToast(%q) = %q, want the target and no restart", "Game Mode", imageToast)
	}
}

// The row must describe the capability without naming the supplementary
// groups that carry it: a group name is an implementation detail no one
// deciding whether to switch this on can act upon.
func TestDeveloperRowNamesTheCapabilityNotTheGroups(t *testing.T) {
	for _, active := range []bool{true, false} {
		row := DeveloperRow(active)
		for _, group := range []string{"docker", "incus-admin", "libvirt", "dialout"} {
			if strings.Contains(row.Subtitle, group) {
				t.Errorf("DeveloperRow(%v).Subtitle = %q, want it not to name the group %q", active, row.Subtitle, group)
			}
		}
	}

	// Turning it on needs an administrator, which the person has to be
	// told before they press the switch, not after.
	if !strings.Contains(DeveloperRow(false).Subtitle, "administrator password") {
		t.Errorf("DeveloperRow(false).Subtitle = %q, want it to disclose the administrator password",
			DeveloperRow(false).Subtitle)
	}
	if DeveloperRow(true).Subtitle == DeveloperRow(false).Subtitle {
		t.Error("DeveloperRow does not distinguish on from off")
	}
}

func TestDeveloperRowDoesNotPromiseContainerOrVMSetup(t *testing.T) {
	// A single developer group, such as dialout, makes the row active even
	// when no container or virtual machine access was granted.
	if got := DeveloperRow(true).Subtitle; got != "Developer Mode is on." {
		t.Errorf("DeveloperRow(true).Subtitle = %q, want an enabled status without claiming container or VM setup", got)
	}
}

// The change only applies to new login sessions, so neither outcome may read
// as immediately effective.
func TestDeveloperResultAlwaysAsksForALogout(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		got := DeveloperResultSubtitle(enabled)
		if !strings.Contains(strings.ToLower(got), "log out and back in") {
			t.Errorf("DeveloperResultSubtitle(%v) = %q, want it to ask for a re-login", enabled, got)
		}
	}
	if DeveloperResultSubtitle(true) == DeveloperResultSubtitle(false) {
		t.Error("DeveloperResultSubtitle does not distinguish the two directions")
	}
}
func TestGameModeConfirmation(t *testing.T) {
	title, body := GameModeConfirmation()
	if title != "Game Mode Requires a Restart" {
		t.Errorf("GameModeConfirmation() title = %q, want 'Game Mode Requires a Restart'", title)
	}
	wantBody := "Switches to the gaming system image with built-in Steam, Gamescope, and the Open Gaming Collective kernel. Requires a restart."
	if body != wantBody {
		t.Errorf("GameModeConfirmation() body = %q, want %q", body, wantBody)
	}
}

func TestGameModeRow(t *testing.T) {
	on := GameModeRow(true, true)
	if on.Title != "Game Mode" || !strings.Contains(on.Subtitle, "Active with Steam") {
		t.Errorf("GameModeRow(true, true) = %+v, want title Game Mode and active subtitle", on)
	}
	offSwitchable := GameModeRow(false, true)
	if offSwitchable.Title != "Game Mode" || !strings.Contains(offSwitchable.Subtitle, "Steam, Gamescope") {
		t.Errorf("GameModeRow(false, true) = %+v, want switchable subtitle", offSwitchable)
	}
	offUnswitchable := GameModeRow(false, false)
	if !strings.Contains(offUnswitchable.Subtitle, "Not available") {
		t.Errorf("GameModeRow(false, false) = %+v, want unavailable subtitle", offUnswitchable)
	}
}

func TestGameModeResultSubtitle(t *testing.T) {
	on := GameModeResultSubtitle(true)
	if !strings.Contains(on, "Restart to switch to Game Mode") {
		t.Errorf("GameModeResultSubtitle(true) = %q, want restart reminder", on)
	}
	off := GameModeResultSubtitle(false)
	if !strings.Contains(off, "Restart to return to standard mode") {
		t.Errorf("GameModeResultSubtitle(false) = %q, want standard mode reminder", off)
	}
}

func TestDockerControlPermissionFollowsObservedDirection(t *testing.T) {
	for _, test := range []struct {
		name                  string
		canEnable, canDisable bool
		whenOff, whenOn       bool
	}{
		{"neither action", false, false, false, false},
		{"enable only", true, false, true, false},
		{"disable only", false, true, false, true},
		{"both actions", true, true, true, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := DockerControlAllowed(false, test.canEnable, test.canDisable); got != test.whenOff {
				t.Errorf("inactive Docker operable=%v, want %v", got, test.whenOff)
			}
			if got := DockerControlAllowed(true, test.canEnable, test.canDisable); got != test.whenOn {
				t.Errorf("active Docker operable=%v, want %v", got, test.whenOn)
			}
		})
	}
}

func TestDockerSubtitleDistinguishesSystemAndClientState(t *testing.T) {
	probeErr := errors.New("socket diagnostic must not be shown")
	for _, test := range []struct {
		name  string
		state devtools.DockerState
		err   error
		want  string
	}{
		{"installable, nothing installed", devtools.DockerState{Available: true}, nil, "Installs Docker for all accounts"},
		{"installed and stopped", devtools.DockerState{Available: true, Installed: true}, nil, "Starts Docker for all accounts"},
		{"ready", devtools.DockerState{Available: true, Installed: true, Active: true, Ready: true}, nil, "Ready for your account"},
		{"new login flag before ready", devtools.DockerState{Active: true, Ready: true, NeedsLogin: true}, probeErr, "Log out and back in"},
		{"wrapped new login", devtools.DockerState{Active: true}, errors.Join(probeErr, devtools.ErrDockerNewLogin), "Log out and back in"},
		{"running without access", devtools.DockerState{Available: true, Installed: true, Active: true, NoAccess: true}, probeErr, "your account can't use it yet. Turn this on to get access."},
		{"active failed ping", devtools.DockerState{Active: true}, probeErr, "Docker is running, but isn't responding"},
		{"failed units read", devtools.DockerState{}, probeErr, "Couldn't check Docker status"},
		{"masked paired unit", devtools.DockerState{Active: true, Unavailable: "Repair the image units."}, probeErr, "Repair the image units."},
		{"new login before unavailable", devtools.DockerState{Active: true, NeedsLogin: true, Unavailable: "Repair the image units."}, probeErr, "Log out and back in"},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := DockerSubtitle(test.state, test.err)
			if !strings.Contains(got, test.want) || strings.Contains(got, probeErr.Error()) || strings.Contains(got, "rootless") {
				t.Fatalf("DockerSubtitle = %q, want %q without raw errors or rootless claims", got, test.want)
			}
			// Docker is its own administrator action, so the row must not
			// promise a Developer Mode promotion that would ask for the
			// password a second time (#990).
			if strings.Contains(got, "Developer Mode") {
				t.Fatalf("DockerSubtitle = %q, want no Developer Mode promotion", got)
			}
			if (test.state.NeedsLogin || errors.Is(test.err, devtools.ErrDockerNewLogin)) && strings.Contains(got, "ready") {
				t.Fatalf("new login rendered as ready: %q", got)
			}
		})
	}
}

// The switch reads on whenever the daemon runs, unless this account has no
// access: an unresponsive daemon must stay stoppable, while a daemon this
// account cannot reach reads off so turning it on asks for the grant.
func TestDockerSwitchOnFollowsThisAccountsAccess(t *testing.T) {
	for _, test := range []struct {
		name  string
		state devtools.DockerState
		want  bool
	}{
		{"not installed", devtools.DockerState{Available: true}, false},
		{"installed and stopped", devtools.DockerState{Available: true, Installed: true}, false},
		{"ready", devtools.DockerState{Available: true, Installed: true, Active: true, Ready: true}, true},
		{"new login", devtools.DockerState{Available: true, Installed: true, Active: true, NeedsLogin: true}, true},
		{"running without access", devtools.DockerState{Available: true, Installed: true, Active: true, NoAccess: true}, false},
		{"running but not responding", devtools.DockerState{Available: true, Installed: true, Active: true}, true},
		{"running with paired unit missing", devtools.DockerState{Available: true, Active: true}, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			on := DockerSwitchOn(test.state)
			if on != test.want {
				t.Fatalf("DockerSwitchOn(%+v) = %v, want %v", test.state, on, test.want)
			}
			// A daemon without access must dispatch enable, never disable.
			if test.state.NoAccess && (DockerControlAllowed(on, false, true) || !DockerControlAllowed(on, true, false)) {
				t.Fatalf("running without access is not routed to docker-enable")
			}
		})
	}
}

// The GUI (Homebrew) and the helper (OS image) ship separately. A helper that
// authorizes docker-enable but not docker-update predates the bottle install
// and fails after authentication on an image without Docker units ("usermod:
// group 'docker' does not exist" on Dakota 20261031 with a v26.10.4 helper).
func TestDockerEnableRequiresABottleCapableHelperWithoutImageUnits(t *testing.T) {
	missing := devtools.DockerState{Available: true}
	installed := devtools.DockerState{Available: true, Installed: true}
	masked := devtools.DockerState{Unavailable: "Repair the image units."}
	for _, test := range []struct {
		name               string
		state              devtools.DockerState
		enable, update     bool
		canEnable, outdate bool
	}{
		{"no units, old helper", missing, true, false, false, true},
		{"no units, current helper", missing, true, true, true, false},
		{"units present, old helper", installed, true, false, true, false},
		{"units present, current helper", installed, true, true, true, false},
		{"no enable action", missing, false, true, false, false},
		{"masked units", masked, true, true, false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := DockerCanEnable(test.state, test.enable, test.update); got != test.canEnable {
				t.Errorf("DockerCanEnable = %v, want %v", got, test.canEnable)
			}
			if got := DockerHelperNeedsUpdate(test.state, test.enable, test.update); got != test.outdate {
				t.Errorf("DockerHelperNeedsUpdate = %v, want %v", got, test.outdate)
			}
		})
	}
	if !strings.Contains(DockerHelperOutdated, "Update, restart") {
		t.Fatalf("outdated-helper subtitle %q does not say how to fix it", DockerHelperOutdated)
	}
}

func TestDockerDisclosureLabelsNameHomebrewScope(t *testing.T) {
	if DockerRuntimeContents == DockerCLIContents || DockerRuntimeContents != "Homebrew · system service" || DockerCLIContents != "Homebrew · command-line tool" {
		t.Fatalf("disclosure labels = %q / %q", DockerRuntimeContents, DockerCLIContents)
	}
}

func TestDockerEditorFailureSeparatesPreviewFromLiveAccess(t *testing.T) {
	live, preview := DockerEditorFailure(false), DockerEditorFailure(true)
	if !strings.Contains(live, "Docker is on") || !strings.Contains(live, "VS Code setup failed") {
		t.Fatalf("live failure = %q", live)
	}
	if !strings.Contains(preview, "[DRY-RUN]") || !strings.Contains(preview, "no changes made") || strings.Contains(preview, "Docker is on") {
		t.Fatalf("preview failure = %q", preview)
	}
}
