package dryrun

import "testing"

func TestRequestedByRecognisesEveryDryRunSpelling(t *testing.T) {
	cases := []struct {
		args []string
		want bool
	}{
		{[]string{"--dry-run"}, true},
		{[]string{"-d"}, true},
		{[]string{"-ds"}, true},
		{[]string{"-sd"}, true},
		{[]string{"--setup", "-d"}, true},
		{[]string{"--", "--dry-run"}, true},
		{[]string{"--", "-d"}, true},
		{[]string{"--ask-bluefin", "--prompt-file", "-draft.txt"}, true},
		{nil, false},
		{[]string{"-s"}, false},
		{[]string{"--setup"}, false},
		{[]string{"--dx-mode"}, false},
	}
	for _, c := range cases {
		if got := RequestedBy(c.args); got != c.want {
			t.Errorf("RequestedBy(%q) = %v, want %v", c.args, got, c.want)
		}
	}
}
