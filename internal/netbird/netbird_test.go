package netbird

import (
	"context"
	"errors"
	"testing"
)

func TestDetect(t *testing.T) {
	previous := runSystemctl
	t.Cleanup(func() { runSystemctl = previous })

	cases := []struct {
		name    string
		out     string
		err     error
		want    State
		wantErr bool
	}{
		{
			name: "loaded and active",
			out:  "LoadState=loaded\nActiveState=active\n",
			want: State{Installed: true, Active: true},
		},
		{
			name: "loaded and inactive",
			out:  "LoadState=loaded\nActiveState=inactive\n",
			want: State{Installed: true, Active: false},
		},
		{
			name: "not found",
			out:  "LoadState=not-found\nActiveState=inactive\n",
			want: State{Installed: false, Active: false},
		},
		{
			name: "masked unit treated as not installed",
			out:  "LoadState=masked\nActiveState=inactive\n",
			want: State{Installed: false, Active: false},
		},
		{
			name:    "systemctl error",
			err:     errors.New("dbus unavailable"),
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runSystemctl = func(_ context.Context, _ ...string) (string, error) {
				return tc.out, tc.err
			}
			got, err := Detect(context.Background())
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Detect() = %+v, want %+v", got, tc.want)
			}
		})
	}
}
