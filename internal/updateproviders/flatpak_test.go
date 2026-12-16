package updateproviders

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/projectbluefin/chairlift/internal/dryrun"
	"github.com/projectbluefin/chairlift/internal/flatpak"
	"github.com/projectbluefin/chairlift/internal/updateflow"
)

// brokenRemoteStub models a healthy flathub and unreachable test-center remote.
// origins lists every installed ref's origin, including runtimes.
func brokenRemoteStub(origins string) string {
	return `state="${0%/*}/updated"
case "$1" in
remotes) [ "$2" = --user ] && printf 'flathub\ntest-center\tno-gpg-verify\n' ;;
list) case "$*" in *--columns=origin*) printf '` + origins + `' ;; esac ;;
update) case "$*" in *--appstream*) exit 0 ;; *) : > "$state" ;; esac ;;
remote-ls)
	case "$6" in
	flathub) [ -e "$state" ] || printf 'Firefox\torg.mozilla.firefox\t131.0\n' ;;
	*) echo "error: Unable to load summary from remote $6: Could not resolve hostname" >&2; exit 1 ;;
	esac ;;
*) exit 1 ;;
esac
exit 0
`
}

// A remote with no installed refs must not fail the check or reconciliation.
func TestFlatpakIgnoresABrokenUnusedRemoteEndToEnd(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	writeStub(t, "flatpak", brokenRemoteStub(`flathub\n`))
	provider := NewFlatpak()

	got, err := provider.Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v, want the unused broken remote ignored", err)
	}
	want := []updateflow.Item{{ID: "org.mozilla.firefox", Name: "Firefox", AvailableVersion: "131.0", Scope: "user"}}
	if !reflect.DeepEqual(got.Items, want) {
		t.Fatalf("Check() items = %#v, want %#v", got.Items, want)
	}

	result, err := provider.Apply(context.Background(), got.Items, nil)
	if err != nil {
		t.Fatalf("Apply() error = %v, want reconciliation to ignore the unused broken remote", err)
	}
	if !result.Changed || result.Preview {
		t.Fatalf("Apply() = %#v, want a verified change", result)
	}
}

// A broken remote an installed application still comes from makes the check
// partial, not failed (#699): the healthy remote's update is still offered,
// and the broken remote is named in Warnings so the row says what it could
// not cover. Before, the error dropped flathub's update and the page read
// "Couldn't check" for every application.
func TestFlatpakReportsABrokenRemoteInUse(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	writeStub(t, "flatpak", brokenRemoteStub(`flathub\ntest-center\n`))

	got, err := NewFlatpak().Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v, want the in-use broken remote reported as a warning", err)
	}
	want := updateflow.CheckResult{
		Items:    []updateflow.Item{{ID: "org.mozilla.firefox", Name: "Firefox", AvailableVersion: "131.0", Scope: "user"}},
		Warnings: []string{"the test-center remote"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Check() = %#v, want %#v", got, want)
	}
}

// Issue #1067: after the bounded AppStream refresh cannot repair an in-use
// remote, a partial check names the broken remote instead of lending the
// failure an unrelated network hint.
func TestFlatpakWarnsForBrokenRemoteOnEmptyPartialCheck(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	writeStub(t, "flatpak", `case "$1" in
remotes)
	if [ "$2" = --system ]; then printf 'flathub\ntest-center\tno-gpg-verify\n'; fi
	exit 0 ;;
list) case "$*" in *--columns=origin*) printf 'test-center\n' ;; esac ;;
remote-ls) case "$6" in flathub) : ;; *) echo "error: Unable to load summary from remote $6" >&2; exit 1 ;; esac ;;
*) exit 1 ;;
esac
`)

	got, err := NewFlatpak().Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v, want the partial empty check reported as a warning", err)
	}
	if len(got.Items) != 0 {
		t.Fatalf("Check() items = %#v, want no invented updates", got.Items)
	}
	if !reflect.DeepEqual(got.Warnings, []string{"the test-center remote"}) {
		t.Fatalf("Check() warnings = %#v, want the broken remote named", got.Warnings)
	}
}

// Issue #1067: a broken in-use remote is refreshed before failure is
// reported; when the refresh repairs its metadata, the recovered update is
// offered with no warning.
func TestFlatpakRecoversBrokenInUseRemoteAfterAppstreamRefresh(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })
	writeStub(t, "flatpak", `state="${0%/*}/refreshed"
case "$1" in
remotes)
	if [ "$2" = --system ]; then printf 'flathub\ntest-center\tno-gpg-verify\n'; fi
	exit 0 ;;
list)
	case "$*" in
	*--columns=origin*) printf 'test-center\n' ;;
	*) printf 'com.brave.Origin\tx86_64\tstable\t1.0\t090909090909\tcurrent\n' ;;
	esac ;;
update)
	case "$*" in
	*--appstream*--noninteractive*--system*test-center) : > "$state" ;;
	*) exit 1 ;;
	esac ;;
remote-ls)
	case "$6" in
	flathub) : ;;
	test-center)
		if [ -e "$state" ]; then
			printf 'Brave Origin\tcom.brave.Origin\t1.1\tbbbbbbbbbbbb\tx86_64\tstable\n'
		else
			echo "error: missing refs" >&2
			exit 1
		fi ;;
	*) exit 1 ;;
	esac ;;
*) exit 1 ;;
esac
`)

	got, err := NewFlatpak().Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v, want the refreshed remote recovered", err)
	}
	want := updateflow.CheckResult{Items: []updateflow.Item{{
		ID:               "com.brave.Origin/x86_64/stable",
		Name:             "Brave Origin",
		CurrentVersion:   "1.0",
		AvailableVersion: "1.1",
		Scope:            "system",
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Check() = %#v, want %#v", got, want)
	}
}

func TestFlatpakEmptyPartialCheckWarnsFromDeps(t *testing.T) {
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(_ context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			if user {
				return nil, nil
			}
			return nil, &flatpak.RemoteError{
				Remote:       "flatpark",
				Installation: "system",
				Err:          errors.New("missing refs"),
				Partial:      true,
			}
		},
	})

	got, err := provider.Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v, want partial empty check to warn", err)
	}
	if len(got.Items) != 0 || !reflect.DeepEqual(got.Warnings, []string{"the flatpark remote"}) {
		t.Fatalf("Check() = %#v, want only the flatpark warning", got)
	}
}

func TestFlatpakCheckSeparatesRemoteFailuresFromScopeFailures(t *testing.T) {
	remote := func(name, installation string) error {
		return &flatpak.RemoteError{Remote: name, Installation: installation, Err: errors.New("unreachable")}
	}
	originsErr := errors.New("origin listing failed")
	tests := []struct {
		name         string
		userErr      error
		systemErr    error
		wantWarnings []string
		wantErr      bool
	}{
		{
			name:         "one remote",
			userErr:      remote("beta", "user"),
			wantWarnings: []string{"the beta remote"},
		},
		{
			name:         "joined remotes deduplicated across scopes",
			userErr:      errors.Join(remote("beta", "user"), remote("gnome-nightly", "user")),
			systemErr:    remote("beta", "system"),
			wantWarnings: []string{"the beta remote", "the gnome-nightly remote"},
		},
		{
			// Without the origins no remote failure can be judged unused,
			// so the scope was not really checked.
			name:    "remote failure joined with a non-remote failure",
			userErr: errors.Join(originsErr, remote("beta", "user")),
			wantErr: true,
		},
		{
			name:      "scope failure beside a remote failure",
			userErr:   remote("beta", "user"),
			systemErr: originsErr,
			wantErr:   true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newFlatpak(FlatpakDeps{
				Installed: func() bool { return true },
				ListUpdates: func(_ context.Context, user bool) ([]flatpak.UpdateInfo, error) {
					if user {
						return []flatpak.UpdateInfo{{Name: "Firefox", ApplicationID: "org.mozilla.firefox", Installation: "user"}}, test.userErr
					}
					return nil, test.systemErr
				},
			})
			got, err := provider.Check(context.Background())
			if test.wantErr {
				if err == nil {
					t.Fatalf("Check() error = nil, want the scope failure reported")
				}
				if len(got.Warnings) != 0 {
					t.Fatalf("Check() warnings = %v with an error; want the error alone", got.Warnings)
				}
				return
			}
			if err != nil {
				t.Fatalf("Check() error = %v, want a partial check", err)
			}
			if len(got.Items) != 1 {
				t.Fatalf("Check() items = %#v, want the update found beside the failed remote", got.Items)
			}
			if !reflect.DeepEqual(got.Warnings, test.wantWarnings) {
				t.Fatalf("Check() warnings = %#v, want %#v", got.Warnings, test.wantWarnings)
			}
		})
	}
}

func TestFlatpakEmptyCheckPreservesRemoteFailures(t *testing.T) {
	userErr := &flatpak.RemoteError{Remote: "flathub", Installation: "user", Err: errors.New("Could not resolve hostname")}
	systemErr := &flatpak.RemoteError{Remote: "flathub", Installation: "system", Err: errors.New("no summary signatures found")}
	tests := []struct {
		name      string
		userErr   error
		systemErr error
	}{
		{name: "user", userErr: userErr},
		{name: "system", systemErr: systemErr},
		{name: "both", userErr: userErr, systemErr: systemErr},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newFlatpak(FlatpakDeps{
				ListUpdates: func(_ context.Context, user bool) ([]flatpak.UpdateInfo, error) {
					if user {
						return nil, test.userErr
					}
					return nil, test.systemErr
				},
			})
			got, err := provider.Check(context.Background())
			for _, wantErr := range []error{test.userErr, test.systemErr} {
				if wantErr != nil && !errors.Is(err, wantErr) {
					t.Errorf("Check() error = %v, want the original remote failure %v", err, wantErr)
				}
			}
			if len(got.Items) != 0 || len(got.Warnings) != 0 {
				t.Fatalf("Check() = %#v, want a failed empty check, not text-only partial warnings", got)
			}
		})
	}
}

// Issue #810: an OCI remote lists an application whose deployed image is
// already current, so `flatpak update` applies nothing while the update
// inventory still shows it. That phantom must not reach Check's items;
// otherwise every run applies nothing and the coordinator reports it as a
// failed update. A differing checksum, even with the same version, is real
// work and is still offered.
func TestFlatpakCheckDropsOnlyPhantomOCIUpdates(t *testing.T) {
	dryrun.Set(false)
	t.Cleanup(func() { dryrun.Set(false) })

	tests := []struct {
		name         string
		remoteRow    string
		installedRow string
		wantItems    []updateflow.Item
	}{
		{
			name:         "OCI alt-id matches the remote checksum",
			remoteRow:    `Ghostty\tcom.mitchellh.ghostty\t1.3.1\taaaaaaaaaaaa\tx86_64\tmaster`,
			installedRow: `com.mitchellh.ghostty\tx86_64\tmaster\t1.3.0\tbbbbbbbbbbbb\tcurrent,alt-id=aaaaaaaaaaaa`,
			wantItems:    nil,
		},
		{
			name:         "OSTree active commit matches the remote checksum",
			remoteRow:    `Firefox\torg.mozilla.firefox\t131.0\taaaaaaaaaaaa\tx86_64\tstable`,
			installedRow: `org.mozilla.firefox\tx86_64\tstable\t131.0\taaaaaaaaaaaa\tcurrent`,
			wantItems:    nil,
		},
		{
			name:         "rebuild keeps the version but changes the checksum",
			remoteRow:    `Ghostty\tcom.mitchellh.ghostty\t1.3.1\tbbbbbbbbbbbb\tx86_64\tmaster`,
			installedRow: `com.mitchellh.ghostty\tx86_64\tmaster\t1.3.1\taaaaaaaaaaaa\tcurrent`,
			wantItems: []updateflow.Item{{
				ID: "com.mitchellh.ghostty/x86_64/master", Name: "Ghostty", CurrentVersion: "1.3.1", AvailableVersion: "1.3.1", Scope: "user",
			}},
		},
		{
			name:         "new version and checksum",
			remoteRow:    `Ghostty\tcom.mitchellh.ghostty\t1.3.2\tbbbbbbbbbbbb\tx86_64\tmaster`,
			installedRow: `com.mitchellh.ghostty\tx86_64\tmaster\t1.3.1\taaaaaaaaaaaa\tcurrent`,
			wantItems: []updateflow.Item{{
				ID: "com.mitchellh.ghostty/x86_64/master", Name: "Ghostty", CurrentVersion: "1.3.1", AvailableVersion: "1.3.2", Scope: "user",
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			writeStub(t, "flatpak", `case "$1" in
remotes) if [ "$2" = --user ]; then printf 'tuna-os\n'; fi ;;
remote-ls) printf '`+tt.remoteRow+`\n' ;;
list) printf '`+tt.installedRow+`\n' ;;
*) exit 1 ;;
esac
`)

			got, err := NewFlatpak().Check(context.Background())
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			if !reflect.DeepEqual(got.Items, tt.wantItems) {
				t.Fatalf("Check() items = %#v, want %#v", got.Items, tt.wantItems)
			}
		})
	}
}

func TestFlatpakUnavailable(t *testing.T) {
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return false },
	})

	if provider.ID() != updateflow.Applications {
		t.Fatalf("provider ID = %q, want %q", provider.ID(), updateflow.Applications)
	}
	if provider.Available() {
		t.Fatal("provider is available when Flatpak is not installed")
	}
}

func TestFlatpakCheckMapsUserAndSystemUpdatesInScopeOrder(t *testing.T) {
	var calls []bool
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(ctx context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			calls = append(calls, user)
			if user {
				return []flatpak.UpdateInfo{{
					Name:          "Firefox",
					ApplicationID: "org.mozilla.firefox",
					NewVersion:    "121",
					Installation:  "user",
				}}, nil
			}
			return []flatpak.UpdateInfo{{
				Name:          "Runtime",
				ApplicationID: "org.example.Runtime",
				NewVersion:    "42",
				Installation:  "system",
			}}, nil
		},
	})

	got, err := provider.Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	want := updateflow.CheckResult{Items: []updateflow.Item{
		{ID: "org.mozilla.firefox", Name: "Firefox", AvailableVersion: "121", Scope: "user"},
		{ID: "org.example.Runtime", Name: "Runtime", AvailableVersion: "42", Scope: "system"},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Check() = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(calls, []bool{true, false}) {
		t.Fatalf("ListUpdates calls = %v, want user then system", calls)
	}
}

func TestFlatpakCheckPreservesSuccessfulScopeWhenOtherScopeFails(t *testing.T) {
	userErr := errors.New("user query failed")
	systemErr := errors.New("system query failed")
	tests := []struct {
		name      string
		user      []flatpak.UpdateInfo
		userError error
		system    []flatpak.UpdateInfo
		systemErr error
		want      []updateflow.Item
		wantErrs  []error
	}{
		{
			name:      "user fails",
			system:    []flatpak.UpdateInfo{{Name: "System App", NewVersion: "2", Installation: "system"}},
			userError: userErr,
			want:      []updateflow.Item{{Name: "System App", AvailableVersion: "2", Scope: "system"}},
			wantErrs:  []error{userErr},
		},
		{
			name:      "system fails",
			user:      []flatpak.UpdateInfo{{Name: "User App", NewVersion: "3", Installation: "user"}},
			systemErr: systemErr,
			want:      []updateflow.Item{{Name: "User App", AvailableVersion: "3", Scope: "user"}},
			wantErrs:  []error{systemErr},
		},
		{
			name:      "both fail",
			userError: userErr,
			systemErr: systemErr,
			wantErrs:  []error{userErr, systemErr},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			provider := newFlatpak(FlatpakDeps{
				Installed: func() bool { return true },
				ListUpdates: func(ctx context.Context, user bool) ([]flatpak.UpdateInfo, error) {
					if user {
						return test.user, test.userError
					}
					return test.system, test.systemErr
				},
			})

			got, err := provider.Check(context.Background())
			if !reflect.DeepEqual(got.Items, test.want) {
				t.Fatalf("Check() items = %#v, want %#v", got.Items, test.want)
			}
			for _, wantErr := range test.wantErrs {
				if !errors.Is(err, wantErr) {
					t.Errorf("Check() error = %v, want it to contain %v", err, wantErr)
				}
			}
			if len(test.wantErrs) == 0 && err != nil {
				t.Fatalf("Check() error = %v, want nil", err)
			}
		})
	}
}

func TestFlatpakApplyUpdatesOnlyScopesInCheckedSnapshot(t *testing.T) {
	tests := []struct {
		name        string
		userItems   []flatpak.UpdateInfo
		systemItems []flatpak.UpdateInfo
		wantCalls   []bool
	}{
		{
			name: "user only",
			userItems: []flatpak.UpdateInfo{{
				Name: "User App", Installation: "user",
			}},
			wantCalls: []bool{true},
		},
		{
			name: "system only",
			systemItems: []flatpak.UpdateInfo{{
				Name: "System App", Installation: "system",
			}},
			wantCalls: []bool{false},
		},
		{
			name: "both scopes",
			userItems: []flatpak.UpdateInfo{{
				Name: "User App", Installation: "user",
			}},
			systemItems: []flatpak.UpdateInfo{{
				Name: "System App", Installation: "system",
			}},
			wantCalls: []bool{true, false},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var calls []bool
			applied := false
			provider := newFlatpak(FlatpakDeps{
				Installed: func() bool { return true },
				ListUpdates: func(ctx context.Context, user bool) ([]flatpak.UpdateInfo, error) {
					if applied {
						return nil, nil
					}
					if user {
						return test.userItems, nil
					}
					return test.systemItems, nil
				},
				Update: func(_ context.Context, _ string, user bool) error {
					calls = append(calls, user)
					applied = true
					return nil
				},
			})

			checked, err := provider.Check(context.Background())
			if err != nil {
				t.Fatalf("Check() error = %v", err)
			}
			result, err := provider.Apply(context.Background(), checked.Items, nil)
			if err != nil {
				t.Fatalf("Apply() error = %v", err)
			}
			if !reflect.DeepEqual(calls, test.wantCalls) {
				t.Fatalf("Update calls = %v, want %v", calls, test.wantCalls)
			}
			if !result.Changed || result.Preview {
				t.Fatalf("Apply() result = %#v, want live changed result", result)
			}
		})
	}
}

func TestFlatpakApplyUsesSuccessfulScopeAfterPartialCheck(t *testing.T) {
	userErr := errors.New("user query failed")
	var calls []bool
	applied := false
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(ctx context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			if user {
				return nil, userErr
			}
			if applied {
				return nil, nil
			}
			return []flatpak.UpdateInfo{{Name: "System App", Installation: "system"}}, nil
		},
		Update: func(_ context.Context, _ string, user bool) error {
			calls = append(calls, user)
			applied = true
			return nil
		},
	})

	checked, err := provider.Check(context.Background())
	if !errors.Is(err, userErr) {
		t.Fatalf("Check() error = %v, want %v", err, userErr)
	}
	if _, err := provider.Apply(context.Background(), checked.Items, nil); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !reflect.DeepEqual(calls, []bool{false}) {
		t.Fatalf("Update calls = %v, want system scope only", calls)
	}
}

func TestFlatpakApplyReportsUnchangedWhenUpdatesRemain(t *testing.T) {
	// `flatpak update` exits 0 and prints "Nothing to update." on a path
	// that applies nothing. The re-list after the command still shows the
	// pending entry, so the provider must not claim the inventory landed.
	var updateCalls int
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(context.Context, bool) ([]flatpak.UpdateInfo, error) {
			return []flatpak.UpdateInfo{{Name: "Compass", Installation: "user"}}, nil
		},
		Update: func(context.Context, string, bool) error {
			updateCalls++
			return nil
		},
	})

	result, err := provider.Apply(context.Background(), []updateflow.Item{{
		Name:  "Compass",
		Scope: "user",
	}}, nil)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if updateCalls != 1 {
		t.Fatalf("Update calls = %d, want 1", updateCalls)
	}
	if result.Changed || result.Preview {
		t.Fatalf("Apply() result = %#v, want unchanged live result", result)
	}
}

func TestFlatpakApplyRetainsOnlyTheScopeThatRemains(t *testing.T) {
	// One scope applied and the other did not: the source as a whole is not
	// complete, so only the remaining scope belongs in the retry.
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(_ context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			if user {
				return nil, nil
			}
			return []flatpak.UpdateInfo{{Name: "System App", Installation: "system"}}, nil
		},
		Update: func(context.Context, string, bool) error { return nil },
	})

	result, err := provider.Apply(context.Background(), []updateflow.Item{
		{Name: "User App", Scope: "user"},
		{Name: "System App", Scope: "system"},
	}, nil)
	if err == nil || len(result.PendingItems) != 1 || result.PendingItems[0].Scope != "system" {
		t.Fatalf("Apply() = %+v, %v; want only system work pending", result, err)
	}
	if result.Changed {
		t.Fatalf("Apply() result = %#v, want unchanged when a scope remains", result)
	}
}

func TestFlatpakApplyPropagatesReconcileFailure(t *testing.T) {
	listErr := errors.New("remote-ls failed")
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(context.Context, bool) ([]flatpak.UpdateInfo, error) {
			return nil, listErr
		},
		Update: func(context.Context, string, bool) error { return nil },
	})

	_, err := provider.Apply(context.Background(), []updateflow.Item{
		{Name: "User App", Scope: "user"},
	}, nil)
	if !errors.Is(err, listErr) {
		t.Fatalf("Apply() error = %v, want it to wrap %v", err, listErr)
	}
}

func TestFlatpakApplyUsesSystemScopeFromNewerCheckAfterOlderCheckCompletes(t *testing.T) {
	var userCalls atomic.Int32
	var systemCalls atomic.Int32
	olderSystemStarted := make(chan struct{})
	releaseOlderSystem := make(chan struct{})
	var updateCalls []bool

	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(ctx context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			if user {
				if userCalls.Add(1) == 1 {
					return []flatpak.UpdateInfo{{Name: "Older User App", Installation: "user"}}, nil
				}
				return nil, nil
			}
			if systemCalls.Add(1) == 1 {
				close(olderSystemStarted)
				<-releaseOlderSystem
				return nil, nil
			}
			return []flatpak.UpdateInfo{{Name: "Newer System App", Installation: "system"}}, nil
		},
		Update: func(_ context.Context, _ string, user bool) error {
			updateCalls = append(updateCalls, user)
			return nil
		},
	})

	olderResult := make(chan updateflow.CheckResult, 1)
	olderErr := make(chan error, 1)
	go func() {
		result, err := provider.Check(context.Background())
		olderResult <- result
		olderErr <- err
	}()
	<-olderSystemStarted

	newerResult := make(chan updateflow.CheckResult, 1)
	newerErr := make(chan error, 1)
	go func() {
		result, err := provider.Check(context.Background())
		newerResult <- result
		newerErr <- err
	}()

	newer := <-newerResult
	if err := <-newerErr; err != nil {
		t.Fatalf("newer Check() error = %v", err)
	}
	close(releaseOlderSystem)
	older := <-olderResult
	if err := <-olderErr; err != nil {
		t.Fatalf("older Check() error = %v", err)
	}

	if !reflect.DeepEqual(older.Items, []updateflow.Item{{
		Name:  "Older User App",
		Scope: "user",
	}}) {
		t.Fatalf("older Check() items = %#v, want older user item", older.Items)
	}
	if !reflect.DeepEqual(newer.Items, []updateflow.Item{{
		Name:  "Newer System App",
		Scope: "system",
	}}) {
		t.Fatalf("newer Check() items = %#v, want newer system item", newer.Items)
	}

	if _, err := provider.Apply(context.Background(), newer.Items, nil); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !reflect.DeepEqual(updateCalls, []bool{false}) {
		t.Fatalf("Update calls = %v, want newer system scope", updateCalls)
	}
}

func TestFlatpakApplyDryRunReportsPreviewWithoutCompletedMutation(t *testing.T) {
	var calls []bool
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		Update: func(_ context.Context, _ string, user bool) error {
			calls = append(calls, user)
			return nil
		},
		DryRun: func() bool { return true },
	})

	result, err := provider.Apply(context.Background(), []updateflow.Item{{
		Name:  "User App",
		Scope: "user",
	}}, nil)
	if err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	if !reflect.DeepEqual(calls, []bool{true}) {
		t.Fatalf("Update calls = %v, want user scope", calls)
	}
	if result.Changed {
		t.Fatal("dry-run Apply() reports a completed mutation")
	}
	if !result.Preview {
		t.Fatal("dry-run Apply() does not report preview")
	}
}

func TestFlatpakApplyReconciliation(t *testing.T) {
	listErr := errors.New("remote-ls failed")

	tests := []struct {
		name               string
		cancelDuringUpdate bool
		items              []updateflow.Item
		postUpdates        []flatpak.UpdateInfo
		listErr            error
		wantChanged        bool
		wantErr            error
	}{
		{
			name: "all applied cleared",
			items: []updateflow.Item{
				{ID: "org.mozilla.firefox", Name: "Firefox", Scope: "user"},
			},
			postUpdates: nil,
			wantChanged: true,
		},
		{
			name: "new update appeared after check but applied ones cleared",
			items: []updateflow.Item{
				{ID: "org.mozilla.firefox", Name: "Firefox", Scope: "user"},
			},
			postUpdates: []flatpak.UpdateInfo{
				{ApplicationID: "org.videolan.VLC", Name: "VLC", Installation: "user"},
			},
			wantChanged: true,
		},
		{
			name: "applied ref still listed",
			items: []updateflow.Item{
				{ID: "org.mozilla.firefox", Name: "Firefox", Scope: "user"},
			},
			postUpdates: []flatpak.UpdateInfo{
				{ApplicationID: "org.mozilla.firefox", Name: "Firefox", Installation: "user"},
			},
			wantChanged: false,
		},
		{
			name: "listing error",
			items: []updateflow.Item{
				{ID: "org.mozilla.firefox", Name: "Firefox", Scope: "user"},
			},
			listErr:     listErr,
			wantChanged: false,
			wantErr:     listErr,
		},
		{
			name:               "ctx cancelled",
			cancelDuringUpdate: true,
			items: []updateflow.Item{
				{ID: "org.mozilla.firefox", Name: "Firefox", Scope: "user"},
			},
			wantChanged: false,
			wantErr:     context.Canceled,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()

			provider := newFlatpak(FlatpakDeps{
				Installed: func() bool { return true },
				Update: func(ctx context.Context, _ string, _ bool) error {
					if test.cancelDuringUpdate {
						cancel()
					}
					return nil
				},
				ListUpdates: func(ctx context.Context, _ bool) ([]flatpak.UpdateInfo, error) {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					if test.listErr != nil {
						return nil, test.listErr
					}
					return test.postUpdates, nil
				},
			})

			result, err := provider.Apply(ctx, test.items, nil)
			if test.wantErr != nil {
				if !errors.Is(err, test.wantErr) {
					t.Fatalf("Apply() error = %v, want error wrapping %v", err, test.wantErr)
				}
			} else if err != nil {
				t.Fatalf("Apply() unexpected error: %v", err)
			}
			if result.Changed != test.wantChanged {
				t.Fatalf("Apply() Changed = %v, want %v", result.Changed, test.wantChanged)
			}
		})
	}
}

func TestFlatpakApplyReportsEachScopeBeforeUpdatingIt(t *testing.T) {
	applied := false
	var events []string
	provider := newFlatpak(FlatpakDeps{
		Installed: func() bool { return true },
		ListUpdates: func(_ context.Context, user bool) ([]flatpak.UpdateInfo, error) {
			if applied {
				return nil, nil
			}
			if user {
				return []flatpak.UpdateInfo{{Name: "User App", Installation: "user"}}, nil
			}
			return []flatpak.UpdateInfo{{Name: "System App", Installation: "system"}}, nil
		},
		Update: func(_ context.Context, _ string, user bool) error {
			events = append(events, fmt.Sprintf("update:user=%t", user))
			applied = true
			return nil
		},
	})

	checked, err := provider.Check(context.Background())
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if _, err := provider.Apply(context.Background(), checked.Items, func(p updateflow.Progress) {
		if p.Source != updateflow.Applications {
			t.Errorf("progress source = %v, want %v", p.Source, updateflow.Applications)
		}
		events = append(events, p.Message)
	}); err != nil {
		t.Fatalf("Apply() error = %v", err)
	}
	want := []string{
		"Updating user applications…",
		"update:user=true",
		"Updating system applications…",
		"update:user=false",
	}
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("Apply() events = %q, want %q", events, want)
	}
}
