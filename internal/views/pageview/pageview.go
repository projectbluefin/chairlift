// Package pageview derives widget-independent page content for the views package.
package pageview

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/projectbluefin/chairlift/internal/devtools"
	"github.com/projectbluefin/chairlift/internal/gpu"
	"github.com/projectbluefin/chairlift/internal/imageinfo"
	"github.com/projectbluefin/chairlift/internal/pkexec"
)

// Row is the text displayed by a view row.
type Row struct {
	Title    string
	Subtitle string
}

// HelpResource is one configured link on the Help page.
type HelpResource struct {
	Title string
	URL   string
}

// Command is the executable and arguments for a configured maintenance action.
type Command struct {
	Name string
	Args []string
}

// HomebrewPackage returns the row text for an installed Homebrew package.
func HomebrewPackage(name, version string, pinned bool) Row {
	subtitle := version
	if pinned {
		subtitle += " · Pinned"
	}
	return Row{Title: name, Subtitle: subtitle}
}

// HomebrewPackageButtonName is the accessible name of an installed-package
// row's button: its label, without a progress ellipsis, followed by the
// package, so "Uninstall" becomes "Uninstall jq" and "Uninstalling…" becomes
// "Uninstalling jq". Every row shows the same words; without the package a
// screen reader announces "Uninstall" again and again.
func HomebrewPackageButtonName(label, name string) string {
	return strings.TrimSuffix(label, "…") + " " + name
}

// PackageListExportSubtitle describes the Apps page's package-list export.
// The export writes Brewfile in the home folder with --force, so it replaces
// any Brewfile there — one the person wrote by hand as much as an earlier
// export — and the subtitle names the file so that person can tell.
const PackageListExportSubtitle = "Saves installed apps and tools to ~/Brewfile so you can reinstall them later. Replaces any existing Brewfile."

// UntrustedTap returns the row text for a software source whose updates
// Homebrew has paused. The source is named, because a person cannot decide
// to trust something they cannot identify, and the count stands in for the
// package list: what matters is how much is stuck, not its taxonomy.
func UntrustedTap(name string, formulae, casks []string) Row {
	count := len(formulae) + len(casks)
	row := Row{Title: name, Subtitle: "Updates paused for this source."}
	switch {
	case count == 1:
		row.Subtitle = "Updates paused for 1 item."
	case count > 1:
		row.Subtitle = fmt.Sprintf("Updates paused for %d items.", count)
	}
	return row
}

// BootcStageButtonLabel is the label of the system-update row's action. The
// action runs the image's stage helper, which downloads the newest version
// and stages it for the next restart, so the button says "Download": a
// button labelled as a check that pulled an image and queued a deployment
// behind an administrator prompt was the shakedown's W3-01.
const BootcStageButtonLabel = "Download"

// BootcStageRunningSubtitle is the system-update expander subtitle while the
// stage helper runs. It names both halves, because the helper checks first
// and downloads only when a newer version exists.
const BootcStageRunningSubtitle = "Looking for a newer version and downloading it…"

// TapTrustConfirmation returns the title and body of the dialog that
// confirms trusting a whole source. count is how many installed programs
// from the source are still untrusted, so the body says exactly how much
// the one click trusts — "all 1 programs" never reaches a person.
func TapTrustConfirmation(name string, count int) (title, body string) {
	title = fmt.Sprintf("Trust Software from %s?", name)
	const caution = "Only trust sources you recognize."
	switch {
	case count == 1:
		body = fmt.Sprintf("Trusts 1 item from %s so it can update. %s", name, caution)
	case count > 1:
		body = fmt.Sprintf("Trusts all %d items from %s so they can update. %s", count, name, caution)
	default:
		body = fmt.Sprintf("Trusts software from %s so it can update. %s", name, caution)
	}
	return title, body
}

// UntrustedTapPackage returns the row text for one installed package from an
// untrusted tap. qualifiedName is the "user/tap/name" form ListUntrustedTaps
// records; both formulae and casks share the same subtitle, so the row takes
// no package kind.
//
// The subtitle names what trusting the package actually buys — that this one
// item will update again — rather than the implementation detail of which tap
// trust list it joins.
func UntrustedTapPackage(qualifiedName string) Row {
	return Row{
		Title:    packageDisplayName(qualifiedName),
		Subtitle: "Updates paused. Trust to allow updates.",
	}
}

// packageDisplayName strips the "user/tap/" prefix from a qualified package
// name and returns the bare name a person recognizes (the same shape the
// Apps page uses for Homebrew rows). It does no error handling because
// ListUntrustedTaps already enforces the three-segment shape; a malformed
// name returns the original string rather than panicking in a view.
func packageDisplayName(qualified string) string {
	if i := strings.LastIndex(qualified, "/"); i >= 0 && i < len(qualified)-1 {
		return qualified[i+1:]
	}
	return qualified
}

// BootcUpdateSubtitle returns the system-update expander subtitle. A
// downloaded update changes nothing until the machine restarts, so the
// waiting state says when it takes effect rather than that it is "staged".
// The idle state describes what the Download action does — a download, an
// administrator password, and nothing until a restart — because those are
// the consequences a person cannot discover from a button label.
func BootcUpdateSubtitle(staged bool, version string) string {
	if !staged {
		return "Downloads the latest operating system version. Installs when you restart. Requires your administrator password."
	}
	if version == "" {
		return "A new version installs when you restart."
	}
	return fmt.Sprintf("Version %s installs when you restart.", version)
}

// BootcStageResultSubtitle returns the subtitle after a staging action
// completes. Nothing waiting after a run that reported no error means the
// system is current. The script's own last line is deliberately not shown:
// it is written for a terminal and can name paths a person has no use for.
func BootcStageResultSubtitle(staged bool, version string) string {
	if staged {
		return BootcUpdateSubtitle(true, version)
	}
	return "Everything is up to date."
}

// BootcStageFailureSubtitle returns the subtitle after a staging action
// failed. It points at Details only when the helper printed something: the
// view hides Details until a line arrives, and a stage can print nothing —
// on Dakota, bootc logged its progress to the journal, not to the pipe.
func BootcStageFailureSubtitle(hadOutput bool) string {
	if hadOutput {
		return "Couldn't download the update. Open Details for more information."
	}
	return "Couldn't download the update."
}

// UpdateBusyToast answers a Download, early-updates, graphics-driver,
// Roll Back, Factory Reset, or Powerwash Restart Now request refused because
// a check, an update run, or a restart already owns the system. Deployment
// changes must not race an update run's staging; a refused click must still
// say why nothing happened.
const UpdateBusyToast = "Wait for the current update to finish."

// PrivilegedFailureToast returns the toast for a privileged action that
// returned err, and whether that toast is an error. failure is the view's
// own plain-language failure text; the views on the Updates page do not
// quote the helper's output, so the window's message-based dismissal check
// never sees pkexec's "Request dismissed". A dismissed authentication prompt
// is not a failure — the helper never ran — so it yields the brief
// pkexec.CancelledMessage instead of a persistent error.
func PrivilegedFailureToast(err error, failure string) (toast string, isError bool) {
	if pkexec.IsAuthDismissed(err) {
		return pkexec.CancelledMessage, false
	}
	return failure, true
}

// StagingLogSubtitle returns the "Details" expander subtitle for a staging
// run whose output is rendered through a bounded rolling window: shown is how
// many lines the expander currently holds and total is how many the stage
// helper has printed.
//
// It names the cap whenever one applied, because a truncated log that reads
// like a complete one is worse than no log at all: someone diagnosing a failed
// stage would otherwise keep looking for a line the view had silently dropped.
// The view hides the expander until the first line arrives, so total <= 0
// never names an empty log as something to view.
func StagingLogSubtitle(shown, total int) string {
	switch {
	case total <= 0:
		return "No output"
	case shown < total:
		return fmt.Sprintf("Showing last %d of %d lines", shown, total)
	case total == 1:
		return "1 line"
	default:
		return fmt.Sprintf("%d lines", total)
	}
}

// ChangelogComparingLabel is the Compare button's label while a comparison
// runs. The view both sets it and tests for it, so it has one spelling; a
// three-dot copy of the ellipsis made the in-flight guard never match.
const ChangelogComparingLabel = "Comparing…"

// FeatureChangeBusyToast answers an optional-feature toggle refused because
// another feature change is still running; each is a privileged updex
// helper call, and two at once would race.
const FeatureChangeBusyToast = "Wait for the current feature change to finish."

// Feature returns the initial row text for an updex feature.
func Feature(name, description string) Row {
	return Row{Title: description, Subtitle: name}
}

// FeatureGroupDescription returns the description after features are loaded.
func FeatureGroupDescription(count int) string {
	if count == 1 {
		return "1 feature available"
	}
	return fmt.Sprintf("%d features available", count)
}

// FeaturesEmptyState decides whether the Features page must explain that it
// offers nothing, and with what text. The page is otherwise blank on a host
// with no ublue-os image descriptor (so no Developer or Gaming group), no
// Podman (so no Printers group), and no optional features for updex to list,
// which reads as a broken page rather than an answer. bluefinGroups is
// whether any Developer or Gaming group was built; printers is whether the
// Printers group was built — a row of switches is an offering, not an empty
// page; optionalFeatures is
// whether the optional-features group is (or may still become) visible — a
// group still checking, or one that could not check, is itself an
// explanation.
func FeaturesEmptyState(bluefinGroups, printers, optionalFeatures bool) (Row, bool) {
	if bluefinGroups || printers || optionalFeatures {
		return Row{}, false
	}
	return Row{
		Title:    "No Extra Features",
		Subtitle: "There are no optional features to set up on this computer.",
	}, true
}

// HelpResources returns configured Help links in their display order with clear action titles.
//
// Each title names what its key holds in the distribution's shipped
// configuration (projectbluefin/common's help_resources_group): website is
// the documentation site and chat is the Ask Bluefin assistant. Titling chat
// as documentation put "Browse Documentation" on the assistant and "Visit
// project website" on the documentation. "Ask for Help" rather than "Ask
// Bluefin" because the Ask Bluefin menu entry opens Troubleshooting on the
// Agents page, a different destination.
//
// issues is the destination of the "Report a Problem" row, already resolved
// by ReportIssueURL.
func HelpResources(website, issues, chat string) []HelpResource {
	candidates := []HelpResource{
		{Title: "Browse Documentation", URL: website},
		{Title: "Report a Problem", URL: issues},
		{Title: "Ask for Help", URL: chat},
	}
	resources := make([]HelpResource, 0, len(candidates))
	for _, resource := range candidates {
		if resource.URL != "" {
			resources = append(resources, resource)
		}
	}
	return resources
}

// bluefinAggregateIssues is the Bluefin-wide issue search the image
// configuration ships as its "Report a Problem" link. It redirects to a
// GitHub cross-repository search, whose "New issue" button belongs to no
// Bluefin repository and can therefore open the signed-in person's own
// projects instead. ChairLift resolves that link to the running image's
// repository, whose new-issue form belongs to the right project.
const bluefinAggregateIssues = "issues.projectbluefin.io"

// ReportIssueURL returns where the "Report a Problem" link opens. configured
// is the help_resources_group.issues value and imageRepo is the GitHub
// repository that accepts reports for the running image ("" when unknown;
// see imageinfo.Info.ReportRepo). The Bluefin-wide aggregate search resolves
// to imageRepo's new-issue form. Every other value is returned exactly as
// configured, because only that aggregate is known not to start a report.
func ReportIssueURL(configured, imageRepo string) string {
	u, err := url.Parse(strings.TrimSpace(configured))
	if err != nil || !strings.EqualFold(u.Hostname(), bluefinAggregateIssues) {
		return configured
	}
	parts := strings.Split(strings.Trim(strings.TrimSpace(imageRepo), "/"), "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return configured
	}
	return "https://github.com/" + parts[0] + "/" + parts[1] + "/issues/new/choose"
}

// MaintenanceCommand returns the invocation for a configured maintenance action.
func MaintenanceCommand(script string, sudo bool) Command {
	if sudo {
		return Command{Name: pkexec.Command, Args: []string{script}}
	}
	return Command{Name: script}
}

// SystemVersionRow returns the compact system-version row: the version a
// person can quote in a support request or compare against release notes,
// and whether a newer one is already waiting. The exact identifiers stay
// behind SystemVersionDetails, because nobody needs a digest to read their
// own version. staged reports that an update is waiting even when its
// version cannot be read, which a composefs host cannot do without root.
func SystemVersionRow(version, released string, staged bool, stagedVersion string) Row {
	row := Row{Title: "System Version"}
	date := formatReleaseDate(released)
	switch {
	case version != "" && date != "":
		row.Subtitle = fmt.Sprintf("Version %s, released %s.", version, date)
	case version != "":
		row.Subtitle = fmt.Sprintf("Version %s.", version)
	case date != "":
		row.Subtitle = fmt.Sprintf("Released %s.", date)
	default:
		row.Subtitle = "Couldn't read this computer's version."
	}
	if staged {
		row.Subtitle = row.Subtitle + " " + BootcUpdateSubtitle(true, stagedVersion)
	}
	return row
}

// SystemVersionDetails returns the rows behind the System version "Details"
// expander: the identifiers a support request asks for, and the only place
// they appear. A row is omitted when its value is unknown, so the expander
// never shows an empty field. The digest is given whole: a shortened one
// cannot identify a build, and these rows exist to be quoted.
func SystemVersionDetails(version, released, source, digest string) []Row {
	candidates := []Row{
		{Title: "Version", Subtitle: version},
		{Title: "Released", Subtitle: formatReleaseDate(released)},
		{Title: "Source", Subtitle: source},
		{Title: "Build ID", Subtitle: digest},
	}
	rows := make([]Row, 0, len(candidates))
	for _, row := range candidates {
		if row.Subtitle != "" {
			rows = append(rows, row)
		}
	}
	return rows
}

// formatReleaseDate renders an image timestamp as a plain date, or "" when
// it is absent or unparseable.
func formatReleaseDate(timestamp string) string {
	parsed, err := time.Parse(time.RFC3339, timestamp)
	if err != nil {
		return ""
	}
	return parsed.Local().Format("2 January 2006")
}

// ChannelRow returns the early-updates switch row text. onTesting is the
// running channel; switchable is false when this system publishes no
// counterpart to switch to, in which case the subtitle says the row is inert
// rather than leaving the user to guess.
//
// The subtitle names the two consequences a person cannot discover
// afterwards: the versions are less tested, and taking one replaces the
// operating system and needs a restart.
func ChannelRow(onTesting, switchable bool) Row {
	row := Row{Title: "Get Updates Early"}
	switch {
	case !switchable:
		row.Subtitle = "Not available on this computer."
	case onTesting:
		row.Subtitle = "Receiving early, less-tested updates. Changing this requires a restart."
	default:
		row.Subtitle = "Get new features sooner, with less testing. Requires a restart."
	}
	return row
}

// ChannelSwitchResultSubtitle returns the subtitle after a channel switch
// completes. It never claims the running system changed: the new version is
// only downloaded, so the restart is the part the user still has to do.
func ChannelSwitchResultSubtitle(toTesting bool) string {
	if toTesting {
		return "Restart to start getting early updates."
	}
	return "Restart to go back to tested updates."
}

// ChannelSameBuildSubtitle returns the early-updates row subtitle when the
// counterpart channel currently points to the same OS build as the booted
// deployment, so a composefs switch cannot run until a newer build lands.
func ChannelSameBuildSubtitle(onTesting bool) string {
	if onTesting {
		return "Already on the same version as tested updates. You can switch back once a newer build is available."
	}
	return "Early updates are currently on the same version you're running. Try again once a newer build is available."
}

// ChannelSameBuildInput captures the current channel lock state and the latest
// registry digest check result for ResolveChannelSameBuild.
type ChannelSameBuildInput struct {
	WasSame         bool
	Same            bool
	RefusedByHelper bool
	RefusedDigest   string
	TargetDigest    string
	OnTesting       bool
	Switchable      bool
	StagedLoaded    bool
	HasPendingImage bool
}

// ChannelSameBuildState describes the channel switch and row updates to apply
// after checking whether the counterpart channel currently matches the booted
// deployment.
type ChannelSameBuildState struct {
	SameAsBooted    bool
	RefusedByHelper bool
	RefusedDigest   string
	UpdateSwitch    bool
	SwitchSensitive bool
	UpdateRow       bool
	RowActivatable  bool
	RowSubtitle     string
}

// ResolveChannelSameBuild computes the channel row and switch transition after
// checking the counterpart channel tag against the booted deployment.
//
// When Same is true, the switch is always disabled and, unless a system switch
// is already staged (HasPendingImage), the row becomes non-activatable with
// the same-build explanation.
//
// When WasSame was set by the privileged helper's same-content refusal
// (RefusedByHelper), a manifest-digest mismatch alone does not prove the
// channels have diverged (a re-pushed stream tag can carry identical composefs
// content under a different manifest digest). The refusal lock holds until
// both RefusedDigest and TargetDigest are non-empty and differ.
//
// When neither Same nor a holding refusal applies and WasSame was true, the
// "same as booted" lock clears; if no system switch is staged and the initial
// staged-deployment check has settled (StagedLoaded), switch sensitivity, row
// activation, and the normal subtitle are restored. If StagedLoaded is false,
// the pending or fail-closed initial state stays intact until it settles.
//
// When WasSame was already false and Same is false, no widget changes are
// needed so existing subtitles (such as a fail-closed error or pending restart)
// remain untouched.
func ResolveChannelSameBuild(in ChannelSameBuildInput) ChannelSameBuildState {
	refusalStillHolds := in.WasSame && in.RefusedByHelper &&
		(in.RefusedDigest == "" || in.TargetDigest == "" || in.TargetDigest == in.RefusedDigest)
	if in.Same || refusalStillHolds {
		state := ChannelSameBuildState{
			SameAsBooted:    true,
			RefusedByHelper: !in.Same && refusalStillHolds,
			UpdateSwitch:    true,
			SwitchSensitive: false,
		}
		if state.RefusedByHelper {
			state.RefusedDigest = in.RefusedDigest
		}
		if !in.HasPendingImage {
			state.UpdateRow = true
			state.RowActivatable = false
			state.RowSubtitle = ChannelSameBuildSubtitle(in.OnTesting)
		}
		return state
	}
	if !in.WasSame {
		return ChannelSameBuildState{SameAsBooted: false}
	}
	state := ChannelSameBuildState{SameAsBooted: false}
	if in.HasPendingImage || !in.StagedLoaded {
		return state
	}
	state.UpdateSwitch = true
	state.SwitchSensitive = in.Switchable
	state.UpdateRow = true
	state.RowActivatable = in.Switchable
	state.RowSubtitle = ChannelRow(in.OnTesting, in.Switchable).Subtitle
	return state
}

// ChannelSwitchSameContentToast explains a channel switch that staged
// nothing because the other channel currently publishes exactly the content
// this host already runs. A re-pushed stream tag can make that true for a
// while, and nothing about it calls for a restart. It names the updates the
// host still gets, in the row's own words, because the switch did not move
// the channel.
func ChannelSwitchSameContentToast(stillOnTesting bool) string {
	stillOn := "tested updates"
	if stillOnTesting {
		stillOn = "early updates"
	}
	return fmt.Sprintf("Already on this content — the other channel publishes the same system right now. You still get %s.", stillOn)
}

// SameContentSwitchToast explains an image switch that staged nothing
// because the target carries exactly the content this host already runs.
// Like a channel switch, the helper exits 0 for that no-op, so the row must
// not claim a restart is due.
func SameContentSwitchToast(target string) string {
	return fmt.Sprintf("Already on this content — switching to %s would install the same system right now.", target)
}

// DeveloperRow returns the developer-tools switch row text. It names the
// capability, never the supplementary groups that carry it: which groups an
// account is added to is an implementation detail of how access is granted,
// where what a person deciding needs is the consequence — an administrator
// password now, and a new login before anything works.
func DeveloperRow(active bool) Row {
	row := Row{Title: "Developer Mode"}
	if active {
		row.Subtitle = "Developer Mode is on."
		return row
	}
	row.Subtitle = "Access containers, virtual machines, and hardware devices. Requires your administrator password."
	return row
}

// DeveloperResultSubtitle returns the subtitle after a developer-tools toggle
// completes. The change only reaches new login sessions, so both outcomes say
// so rather than implying an immediate effect.
func DeveloperResultSubtitle(enabled bool) string {
	if enabled {
		return "Log out and back in to finish turning this on."
	}
	return "Log out and back in to finish turning this off."
}

// ShowGamingGroup reports whether the Gaming preference group should be shown
// for the running OS variant. Bazzite ships its own gaming stack and has no
// non-gaming switch target, so the group is omitted there.
func ShowGamingGroup(variant imageinfo.Variant) bool {
	return variant != imageinfo.VariantBazzite
}

// ShowChannelGroup reports whether the Release Channel / Advanced group should
// be shown for the running OS variant. Channel switching is left off on
// Bazzite.
func ShowChannelGroup(variant imageinfo.Variant) bool {
	return variant != imageinfo.VariantBazzite
}

// DockerControlAllowed follows the requested direction, including after a
// successful mutation changes which helper action the switch would dispatch.
// on is DockerSwitchOn's answer, not merely whether a unit runs.
func DockerControlAllowed(on, canEnable, canDisable bool) bool {
	return (!on && canEnable) || (on && canDisable)
}

// DockerHelperOutdated is the Docker row's subtitle when the image's
// privileged helper predates the Homebrew-bottle install (v26.11.1).
const DockerHelperOutdated = "Requires a newer system version. Update, restart, and try again."

// DockerCanEnable reports whether the installed helper can turn Docker on
// here. The GUI ships through Homebrew and the helper through the OS image,
// so they can disagree. Every released helper authorizes docker-enable, but
// only one that also authorizes docker-update (v26.11.1+) can create the
// docker group and install the runtime when the image ships no Docker units;
// an older one fails after authentication with "group 'docker' does not exist".
func DockerCanEnable(state devtools.DockerState, enable, update bool) bool {
	return state.Available && enable && (state.Installed || update)
}

// DockerHelperNeedsUpdate reports that only the image's helper version stands
// between this host and enabling Docker, so the row says to update.
func DockerHelperNeedsUpdate(state devtools.DockerState, enable, update bool) bool {
	return state.Available && enable && !DockerCanEnable(state, enable, update)
}

// DockerSwitchOn reports whether the Docker switch reads on: the daemon runs
// and this account is not shut out of it. A running daemon whose socket does
// not answer (or whose paired unit is missing) stays on, so it can be stopped.
// A daemon that runs without access for this account reads off, so turning
// the switch on dispatches docker-enable, which grants that access.
func DockerSwitchOn(state devtools.DockerState) bool {
	return state.Active && !state.NoAccess
}

// Disclosure subtitles for the Docker row's package list. The daemon set is
// installed by the privileged helper from verified Homebrew bottles into a
// root-owned location; the CLI set is ordinary user-scope Homebrew formulae.
const (
	DockerRuntimeContents = "Homebrew · system service"
	DockerCLIContents     = "Homebrew · command-line tool"
)

// DockerSubtitle distinguishes system activation from this session's access.
//
// Docker is turned on by its own fixed helper, which installs the daemon and
// grants the docker group, so enabling it never promotes Developer Mode and
// asks for exactly the one administrator password these subtitles name (#990).
func DockerSubtitle(state devtools.DockerState, err error) string {
	switch {
	case state.NeedsLogin || errors.Is(err, devtools.ErrDockerNewLogin):
		return "Log out and back in to use Docker with your new access."
	case state.Unavailable != "":
		return state.Unavailable
	case state.Ready:
		return "Ready for your account."
	case state.NoAccess:
		return "Docker is running, but your account can't use it yet. Turn this on to get access."
	case state.Active:
		return "Docker is running, but isn't responding."
	case err != nil:
		return "Couldn't check Docker status."
	case !state.Installed:
		return "Installs Docker for all accounts. Requires your administrator password."
	default:
		return "Starts Docker for all accounts. Requires your administrator password."
	}
}

func DockerEditorFailure(preview bool) string {
	if preview {
		return "[DRY-RUN] Preview: VS Code setup didn't finish — no changes made"
	}
	return "Docker is on, but VS Code setup failed. Details are in the log."
}

// Compass row text. The check reads both Flatpak installations and the
// remote list before the switch can be used.
const (
	CompassTitle               = "Compass"
	CompassCheckingSubtitle    = "Checking whether Compass is installed…"
	CompassUnavailableSubtitle = "Couldn't check whether Compass is installed."
)

// CompassSubtitle returns the Compass row's subtitle for an observed state.
// supported reports whether Compass is published for this architecture and
// remote whether the FlatPark remote Compass installs from exists.
func CompassSubtitle(installed, supported, remote bool) string {
	switch {
	case installed:
		return "Installed for all accounts. Open Compass from the app launcher."
	case !supported:
		return "Only available on x86_64 computers."
	case !remote:
		return "Requires the FlatPark software source."
	default:
		return "A fast, keyboard-first launcher for apps, files, and commands. Installs from FlatPark."
	}
}

// CompassWorkingSubtitle returns the subtitle while Compass is being
// installed or removed.
func CompassWorkingSubtitle(enable bool) string {
	if enable {
		return "Installing…"
	}
	return "Removing…"
}

// CompassToast returns the toast after a Compass toggle. failed reports an
// install or removal error; changed reports whether a command actually ran.
func CompassToast(dryRun, enable, changed, failed bool) (toast string, isError bool) {
	verb := "removed"
	if enable {
		verb = "installed"
	}
	switch {
	case failed && enable:
		return "Couldn't install Compass. Try again.", true
	case failed:
		return "Couldn't remove Compass. Try again.", true
	case dryRun:
		return fmt.Sprintf("[DRY-RUN] Preview: Compass would be %s — no changes made", verb), false
	case !changed:
		return "Nothing needed changing.", false
	default:
		return fmt.Sprintf("Compass %s.", verb), false
	}
}

// CompassShortcutFailedToast answers a Compass toggle whose install or
// removal step worked while the Super+Space shortcut change did not. The
// removal text does not say Compass was removed, because a copy installed
// outside Flatpak stays.
func CompassShortcutFailedToast(enable bool) string {
	if enable {
		return "Compass is installed, but the Super+Space shortcut couldn't be set."
	}
	return "The Super+Space shortcut for Compass couldn't be removed."
}

// GameModeConfirmation returns the exact title and body for the Game Mode switch warning.
func GameModeConfirmation() (title, body string) {
	return "Game Mode Requires a Restart",
		"Switches to the gaming system image with built-in Steam, Gamescope, and the Open Gaming Collective kernel. Requires a restart."
}

// GameModeRow returns the Game Mode row presentation.
func GameModeRow(active, canSwitch bool) Row {
	row := Row{Title: "Game Mode"}
	if active {
		row.Subtitle = "Active with Steam, Gamescope, and the Open Gaming Collective kernel."
		return row
	}
	if !canSwitch {
		row.Subtitle = "Not available on this computer."
		return row
	}
	row.Subtitle = "Includes built-in Steam, Gamescope, and the Open Gaming Collective kernel. Requires a restart."
	return row
}

// GameModeResultSubtitle returns the subtitle for Game Mode after a switch stages.
func GameModeResultSubtitle(enabled bool) string {
	if enabled {
		return "Restart to switch to Game Mode."
	}
	return "Restart to return to standard mode."
}

// BootcRollbackRow returns the previous-version row text. version and
// timestamp describe the deployment the host would return to; either may be
// empty. The caller shows the row only once bootc reports that deployment,
// so empty arguments mean its details are unreadable, never that nothing is
// kept: a composefs host reads neither the rollback's version label nor its
// image creation time without root (#521).
//
// It is deliberately a single row naming one destination, not a history
// browser: going back has exactly one target — the version the host still
// keeps — so offering a choice would imply a capability the operation does
// not have.
func BootcRollbackRow(version, timestamp string) Row {
	row := Row{Title: "Go Back to the Previous Version"}
	date := formatReleaseDate(timestamp)
	switch {
	case version == "" && date == "":
		// A destination exists; only its date is unreadable. Saying
		// nothing is kept would be the one wrong answer here.
		row.Subtitle = "Return to the previous version the next time you restart."
	case version == "":
		row.Subtitle = fmt.Sprintf("Return to the version from %s the next time you restart.", date)
	case date == "":
		row.Subtitle = fmt.Sprintf("Return to version %s the next time you restart.", version)
	default:
		row.Subtitle = fmt.Sprintf("Return to version %s from %s the next time you restart.", version, date)
	}
	return row
}

// BootcRollbackResultSubtitle returns the subtitle after going back is
// requested. It only changes which version starts next, so it never claims
// the running system changed.
func BootcRollbackResultSubtitle() string {
	return "The previous version starts the next time you restart."
}

// AutomaticUpdatesRow returns the automatic-background-updates switch row
// text. It is one row rather than bluefinctl's strategy picker, schedule
// rows, and per-layer switches, so its subtitle has to carry what the switch
// actually governs.
func AutomaticUpdatesRow(enabled bool) Row {
	row := Row{Title: "Automatic Updates"}
	if enabled {
		row.Subtitle = "Updates download in the background and install when you restart."
		return row
	}
	row.Subtitle = "Updates install only when you ask."
	return row
}

// AutomaticUpdatesResultSubtitle returns the subtitle after the switch is
// toggled. Turning automatic updates on does not update anything right now,
// so neither outcome implies an immediate change.
func AutomaticUpdatesResultSubtitle(enabled bool) string {
	if enabled {
		return "Automatic updates are on."
	}
	return "Automatic updates are off. Update from this page when you're ready."
}

// GraphicsDriverRow returns the graphics-driver row text. current is the
// driver the running system carries, hardware describes the detected
// graphics chip, and recommended is non-empty only when a switch is both
// possible and worthwhile.
//
// The row is informational whenever there is nothing to offer, which is the
// common case. When there is something to offer it names the hardware the
// driver is for and the restart it costs, and promises nothing about speed:
// what a driver switch buys varies per machine, and this row cannot know.
func GraphicsDriverRow(current, hardware, recommended string) Row {
	row := Row{Title: "Graphics Driver"}
	// gpu.Set.Describe answers with a sentence, not a name, when nothing
	// was detected (a virtual machine); interpolating it produced "for your
	// No graphics hardware detected graphics".
	if hardware == (gpu.Set{}).Describe() {
		hardware = ""
	}
	switch {
	case recommended != "" && hardware != "":
		row.Subtitle = fmt.Sprintf("Switch to the %s driver for %s graphics. Requires a restart.", recommended, hardware)
	case recommended != "":
		row.Subtitle = fmt.Sprintf("Switch to the %s driver. Requires a restart.", recommended)
	case current != "" && hardware != "":
		row.Subtitle = fmt.Sprintf("Using the %s driver for your %s graphics.", current, hardware)
	case current != "":
		row.Subtitle = fmt.Sprintf("Using the %s driver.", current)
	case hardware != "":
		row.Subtitle = fmt.Sprintf("Your graphics: %s.", hardware)
	default:
		row.Subtitle = "No graphics hardware found."
	}
	return row
}

// GraphicsDriverResultSubtitle returns the subtitle after a driver switch is
// requested. Like a channel switch it only downloads the new version, so it
// never claims the running system changed.
func GraphicsDriverResultSubtitle(driver string) string {
	return fmt.Sprintf("Restart to use the %s driver.", driver)
}

// Recovery rows. These two are not maintenance — they are what a person
// reaches for when something has already gone wrong — so their text has one
// job: state the real scope. Neither removes "everything", and a row that
// implied it would be talking someone out of the action that would have
// helped them, or into one that does more than they wanted.
//
// The confirmation dialogs below are the authority on irreversibility; these
// rows are the resting text of the page.
//
// Flatpak and Distrobox stay named here on purpose: Powerwash removes
// exactly those and leaves everything on the Apps page (and other
// containers), so "your apps" alone would claim a wider scope than the
// action has (#525).

// PowerwashRow returns the Powerwash row text.
func PowerwashRow() Row {
	return Row{
		Title:    "Remove Flatpak Apps and Containers",
		Subtitle: "Removes all Flatpak apps and Distrobox containers in your account. Your files and Apps page packages stay.",
	}
}

// PowerwashResultSubtitle returns the subtitle after a Powerwash run,
// counted from internal/powerwash.Summarize. A step whose tool is not
// installed had nothing to remove, which is neither success nor failure, so
// a run that skipped everything must not read as though it cleared the
// machine.
func PowerwashResultSubtitle(succeeded, failed int) string {
	switch {
	case failed > 0 && succeeded > 0:
		return "Some apps or containers couldn't be removed. Try again."
	case failed > 0:
		return "Couldn't remove anything. Try again."
	case succeeded > 0:
		return "Removed your Flatpak apps and containers."
	default:
		return "There was nothing to remove."
	}
}

// PowerwashConfirmation returns the title and body of the confirmation
// dialog Powerwash must show before it runs, since removing every installed
// application and container cannot be undone from within ChairLift.
func PowerwashConfirmation() (title, body string) {
	return "Remove Flatpak Apps and Containers?",
		"Removes all Flatpak apps and Distrobox containers in your account. " +
			"Your files and Apps page packages stay. " +
			"This can't be undone."
}

// FactoryResetUnavailableRow returns the informational Factory Reset row shown
// on composefs hosts while upstream bootc does not yet support resetting the
// deployment. It exposes no button or action.
func FactoryResetUnavailableRow() Row {
	return Row{
		Title:    "Factory Reset",
		Subtitle: "Not available yet. Waiting on upstream support to reset composefs systems.",
	}
}

// FactoryResetRow returns the Factory Reset row text.
func FactoryResetRow() Row {
	return Row{
		Title:    "Factory Reset",
		Subtitle: "Reinstall the operating system the next time you restart. Your files and apps stay.",
	}
}

// FactoryResetConfirmation returns the title and body of the confirmation
// dialog Factory Reset must show before it runs. The body says plainly that
// the reset method is still experimental — bootc's reset path is not
// stabilized upstream (it runs with --experimental), and a confirmation that
// omitted that fact would be hiding the one piece of information most likely
// to change a user's mind.
func FactoryResetConfirmation() (title, body string) {
	return "Factory Reset This Computer?",
		"Reinstalls the operating system on your next restart and discards system changes. " +
			"Your files and apps stay. " +
			"This feature is experimental and can't be undone."
}

// FactoryResetResultSubtitle returns the subtitle after a factory reset is
// applied. Like a channel switch it only stages the change.
func FactoryResetResultSubtitle() string {
	return "Restart to finish resetting this computer."
}

// KVMAccessNeedsNewLogin is shown after virtualization access was granted to
// an account whose current session cannot use it yet. devtools.ErrNewLogin's
// own text is a Go error string, lower-case and phrased for a log.
const KVMAccessNeedsNewLogin = "Virtualization access granted. Log out and back in, then turn on WSL Mode again."
