package netmon

import (
	"errors"
	"os"
	"testing"
)

func TestParse(t *testing.T) {
	failed := errors.New("exit status 1")
	for _, test := range []struct {
		output  string
		err     error
		enabled bool
		wantErr bool
	}{
		{"enabled\n", nil, true, false},
		{"disabled\n", failed, false, false},
		{"", failed, false, true},
		{"", nil, false, true},
	} {
		enabled, err := parse(test.output, test.err)
		if enabled != test.enabled || (err != nil) != test.wantErr {
			t.Errorf("parse(%q, %v) = %v, %v", test.output, test.err, enabled, err)
		}
	}
}

func TestAvailableIn(t *testing.T) {
	dir := t.TempDir()
	if availableIn([]string{dir}) {
		t.Fatal("available without the unit")
	}
	if err := os.WriteFile(dir+"/"+Unit, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if !availableIn([]string{dir}) {
		t.Fatal("unavailable with the unit")
	}
}
