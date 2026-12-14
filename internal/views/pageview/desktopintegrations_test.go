package pageview

import (
	"errors"
	"testing"

	"github.com/projectbluefin/chairlift/internal/netbird"
	"github.com/projectbluefin/chairlift/internal/shellextensions"
)

// TestDesktopExtensionRowNeverShowsAnUnobservedEnable holds every catalog
// entry, including Tailscale whose catalog default is on, to GNOME's observed
// state: a missing extension or unreadable extension list shows off.
func TestDesktopExtensionRowNeverShowsAnUnobservedEnable(t *testing.T) {
	for _, extension := range shellextensions.Catalog() {
		cases := []struct {
			name   string
			states map[string]shellextensions.State
			err    error
			want   DesktopIntegrationRow
		}{
			{
				name: "load error",
				err:  errors.New("gnome-extensions: not found"),
				want: DesktopIntegrationRow{
					Subtitle: "Requires GNOME.",
					Tooltip:  "Requires GNOME.",
				},
			},
			{
				name:   "not installed",
				states: map[string]shellextensions.State{},
				want: DesktopIntegrationRow{
					Subtitle: "Not available on this computer.",
					Tooltip:  "Not available on this computer.",
				},
			},
			{
				name:   "installed and enabled",
				states: map[string]shellextensions.State{extension.UUID: {Installed: true, Enabled: true}},
				want:   DesktopIntegrationRow{Active: true, Sensitive: true, Subtitle: extension.Description},
			},
			{
				name:   "installed and disabled",
				states: map[string]shellextensions.State{extension.UUID: {Installed: true}},
				want:   DesktopIntegrationRow{Sensitive: true, Subtitle: extension.Description},
			},
		}
		for _, tc := range cases {
			if got := DesktopIntegration(extension, tc.states, tc.err); got != tc.want {
				t.Errorf("%s %s: DesktopIntegration() = %+v, want %+v", extension.UUID, tc.name, got, tc.want)
			}
		}
	}
}

func TestNetBirdRowPresentation(t *testing.T) {
	cases := []struct {
		name            string
		service         netbird.State
		serviceErr      error
		helperSupported bool
		want            DesktopIntegrationRow
	}{
		{
			name:            "service read error",
			serviceErr:      errors.New("systemctl unavailable"),
			helperSupported: true,
			want: DesktopIntegrationRow{
				Subtitle: "Not available on this computer.",
				Tooltip:  "Not available on this computer.",
			},
		},
		{
			name:            "service not installed",
			service:         netbird.State{Installed: false},
			helperSupported: true,
			want: DesktopIntegrationRow{
				Subtitle: "Not available on this computer.",
				Tooltip:  "Not available on this computer.",
			},
		},
		{
			name:            "helper missing netbird actions",
			service:         netbird.State{Installed: true, Active: true},
			helperSupported: false,
			want: DesktopIntegrationRow{
				Active:   true,
				Subtitle: "Requires a newer system helper.",
				Tooltip:  "Requires a newer system helper.",
			},
		},
		{
			name:            "installed and inactive",
			service:         netbird.State{Installed: true, Active: false},
			helperSupported: true,
			want: DesktopIntegrationRow{
				Active:    false,
				Sensitive: true,
				Subtitle:  "Use NetBird instead of Tailscale in GNOME Quick Settings.",
			},
		},
		{
			name:            "installed and active",
			service:         netbird.State{Installed: true, Active: true},
			helperSupported: true,
			want: DesktopIntegrationRow{
				Active:    true,
				Sensitive: true,
				Subtitle:  "Use NetBird instead of Tailscale in GNOME Quick Settings.",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := NetBirdIntegration(tc.service, tc.serviceErr, tc.helperSupported); got != tc.want {
				t.Errorf("NetBirdIntegration() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
