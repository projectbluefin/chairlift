package dryrun

import "strings"

// RequestedBy reports whether a command line (os.Args[1:]) asks for dry-run:
// --dry-run, -d, or a group of short options that contains d (-ds, -sd).
// GLib parses the same arguments afterwards and accepts short options grouped
// behind one dash, so this scan must accept them too. Every short option
// ChairLift registers is a flag without a value, so a d anywhere in a
// single-dash group is the dry-run flag. Every argument is scanned, as the
// scan this replaces did, including any after a bare "--": a false positive
// can only turn dry-run on, which is the safe side.
func RequestedBy(args []string) bool {
	for _, arg := range args {
		if arg == "--dry-run" {
			return true
		}
		if len(arg) > 1 && arg[0] == '-' && arg[1] != '-' && strings.Contains(arg[1:], "d") {
			return true
		}
	}
	return false
}
