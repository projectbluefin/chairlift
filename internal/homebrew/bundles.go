package homebrew

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
)

const maxBundleDescriptionBytes = 64 * 1024

// Bundle describes one installable Brewfile discovered from configured
// bundle directories.
type Bundle struct {
	Name        string
	Description string
	Path        string
	ItemCount   int
}

// AvailableBundles discovers regular *.Brewfile entries immediately inside
// each configured directory. Missing directories are ignored because bundle
// paths may target a different distribution variant. Other path and file
// errors are joined and returned alongside any bundles that were discovered.
//
// Exact duplicate paths are emitted once. Same-named files in different
// directories remain distinct and are ordered by name, then absolute path.
func AvailableBundles(paths []string) ([]Bundle, error) {
	var (
		bundles  []Bundle
		problems []error
		seen     = make(map[string]struct{})
	)

	for _, configuredPath := range paths {
		if configuredPath == "" {
			problems = append(problems, errors.New("bundle directory path is empty"))
			continue
		}

		dir, err := filepath.Abs(configuredPath)
		if err != nil {
			problems = append(problems, fmt.Errorf("resolve bundle directory %q: %w", configuredPath, err))
			continue
		}
		dir = filepath.Clean(dir)

		entries, err := os.ReadDir(dir)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			problems = append(problems, fmt.Errorf("read bundle directory %q: %w", dir, err))
			continue
		}

		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".Brewfile") {
				continue
			}

			path := filepath.Join(dir, entry.Name())
			if _, ok := seen[path]; ok {
				continue
			}
			seen[path] = struct{}{}

			info, err := os.Stat(path)
			if err != nil {
				problems = append(problems, fmt.Errorf("inspect Brewfile %q: %w", path, err))
				continue
			}
			if !info.Mode().IsRegular() {
				continue
			}

			description, err := readBundleDescription(path)
			if err != nil {
				problems = append(problems, fmt.Errorf("read Brewfile %q: %w", path, err))
				continue
			}

			name := strings.TrimSuffix(entry.Name(), ".Brewfile")
			if name == "" {
				name = entry.Name()
			}
			itemCount, _ := countBundleItems(path)
			bundles = append(bundles, Bundle{
				Name:        name,
				Description: description,
				Path:        path,
				ItemCount:   itemCount,
			})
		}
	}

	sort.Slice(bundles, func(i, j int) bool {
		if bundles[i].Name != bundles[j].Name {
			return bundles[i].Name < bundles[j].Name
		}
		return bundles[i].Path < bundles[j].Path
	})

	return bundles, errors.Join(problems...)
}

func readBundleDescription(path string) (description string, resultErr error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() {
		resultErr = errors.Join(resultErr, file.Close())
	}()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), maxBundleDescriptionBytes)

	var commentLines []string
	inCommentBlock := false

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "#") {
			inCommentBlock = true
			content := strings.TrimSpace(strings.TrimPrefix(line, "#"))
			if content != "" {
				commentLines = append(commentLines, content)
			}
		} else if line == "" && !inCommentBlock {
			// Skip leading empty lines before any comment block
			continue
		} else {
			// Hit the end of the leading comment block
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return "", err
	}

	if len(commentLines) > 0 {
		return strings.Join(commentLines, " "), nil
	}

	base := filepath.Base(path)
	name := strings.TrimSuffix(base, ".Brewfile")
	return humanizeBundleName(name), nil
}

// humanizeBundleName converts a bundle filename or identifier into a human-readable title.
func humanizeBundleName(name string) string {
	cleaned := strings.ReplaceAll(name, "-", " ")
	cleaned = strings.ReplaceAll(cleaned, "_", " ")
	words := strings.Fields(cleaned)
	if len(words) == 0 {
		return name
	}
	acronyms := map[string]string{
		"cli": "CLI",
		"ai":  "AI",
		"k8s": "K8s",
		"ide": "IDE",
		"dx":  "DX",
		"gui": "GUI",
		"vm":  "VM",
		"os":  "OS",
	}
	for i, w := range words {
		lower := strings.ToLower(w)
		if acr, ok := acronyms[lower]; ok {
			words[i] = acr
		} else {
			runes := []rune(lower)
			if len(runes) > 0 {
				runes[0] = unicode.ToUpper(runes[0])
			}
			words[i] = string(runes)
		}
	}
	return strings.Join(words, " ")
}

// BundleItemKind names the Brewfile directive that introduced an entry.
// Brewfile recognises five entry kinds (brew, cask, flatpak, mas, vscode)
// and a tap directive that has nothing to install on its own; taps are not
// items, so the kind stays the installable set.
type BundleItemKind string

const (
	BundleItemBrew    BundleItemKind = "brew"
	BundleItemCask    BundleItemKind = "cask"
	BundleItemFlatpak BundleItemKind = "flatpak"
	BundleItemMas     BundleItemKind = "mas"
	BundleItemVSCode  BundleItemKind = "vscode"
)

// BundleItem is one installable entry in a Brewfile. The on-disk identifier
// is whatever the Brewfile spells in quotes (a formula name, a cask token,
// a Flatpak ref, an App Store id, a VS Code extension id); Kind records
// which directive it came from so a presenter can group or label the list.
type BundleItem struct {
	Name        string
	Kind        BundleItemKind
	Description string
	// Remote is the Flatpak remote a flatpak entry names for its install:
	// empty for upstream brew bundle's Flathub default, or one of the
	// remotes the image ships as a system remote (see
	// imageShippedFlatpakRemotes). Entries of the other kinds never set
	// it.
	Remote string
}

// AvailableItems is the cap used by both the bundle scanner and the
// presenter. Reading more would let a runaway file dominate a GTK widget
// and silently crop a real collection's tail; the same value in both
// places keeps the row count honest.
const AvailableItems = 256

// bundleEntryPrefixes lists the installable Brewfile directives. The order
// matches BundleItemKind, so the presenter's grouping reads in the same
// sequence a reader meets in the file: formulae first, then graphical apps,
// then non-Homebrew installables. Keeping the prefix list in one place
// removes any way for the count, the presenter, and the parser to disagree
// on what counts as an entry.
var bundleEntryPrefixes = []string{"brew ", "cask ", "flatpak ", "mas ", "vscode "}

// BundleContents returns recognized entries and whether every scanned line
// belongs to the closed, literal Brewfile subset safe for a whole-file install.
// Unknown directives, Ruby, options we cannot interpret, truncated reads, and
// malformed lines keep their readable entries but forbid executing the file.
// No Brewfile content is evaluated. Entries are deduplicated by kind and name.
func BundleContents(path string) ([]BundleItem, bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = file.Close() }()

	var items []BundleItem
	safe := true
	seen := make(map[BundleItemKind]map[string]struct{})
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), maxBundleDescriptionBytes)
	for scanner.Scan() {
		if len(items) >= AvailableItems {
			return items, false, nil
		}
		if !safeBundleLine(scanner.Text()) {
			safe = false
		}
		kind, name, remote, ok := parseBundleItemLine(scanner.Text())
		if !ok {
			continue
		}
		bucket := seen[kind]
		if bucket == nil {
			bucket = make(map[string]struct{})
			seen[kind] = bucket
		}
		if _, dup := bucket[name]; dup {
			continue
		}
		bucket[name] = struct{}{}
		items = append(items, BundleItem{Name: name, Kind: kind, Remote: remote})
	}
	if err := scanner.Err(); err != nil {
		return items, false, err
	}
	return items, safe, nil
}

// safeBundleLine recognizes literal installs and literal trust declarations.
// Anything not understood must use selected per-manager installs, never Ruby.
func safeBundleLine(raw string) bool {
	line := strings.TrimSpace(raw)
	if line == "" || strings.HasPrefix(line, "#") {
		return true
	}
	command, rest, ok := strings.Cut(line, " ")
	if !ok || (command != "brew" && command != "cask" && command != "flatpak" && command != "tap") {
		return false
	}
	name, tail, ok := bundleEntryToken(strings.TrimSpace(rest))
	if !ok || name == "" {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("@+._/-", r) {
			return false
		}
	}
	if command == "tap" && (strings.Count(name, "/") != 1 || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/")) {
		return false
	}
	// Comments cannot add an executable Ruby expression. The quoted token
	// was validated above, so a # here is outside it, never interpolation.
	tail, _, _ = strings.Cut(tail, "#")
	tail = strings.TrimSpace(tail)
	if tail == "" {
		return true
	}
	if command == "flatpak" {
		return safeFlatpakRemote(tail)
	}
	options, ok := strings.CutPrefix(tail, ",")
	if !ok {
		return false
	}
	options = strings.TrimSpace(options)
	return options == "trusted: true" || options == "trusted: false"
}

// imageShippedFlatpakRemotes are the remotes a flatpak entry may name: the
// ones a Bluefin-family image configures as system remotes. Flathub is
// upstream brew bundle's default, and FlatPark ships through
// /usr/share/flatpak/remotes.d (internal/compass installs from it the same
// way). A remote a Brewfile could point the system at itself — a URL, an
// unknown name, the flatpak_remote directive — stays outside the closed
// literal subset: adding a repository is a distribution decision, not one
// a Brewfile may make.
var imageShippedFlatpakRemotes = map[string]bool{
	"flathub":  true,
	"flatpark": true,
}

// safeFlatpakRemote reports whether a flatpak directive's trailing options
// stay within the closed literal subset: none at all, or a single
// `remote:` naming one of the image-shipped remotes. Anything else forbids
// the whole-file install path.
func safeFlatpakRemote(tail string) bool {
	rest, hasOptions := strings.CutPrefix(tail, ",")
	if !hasOptions {
		return false
	}
	option, value, ok := strings.Cut(strings.TrimSpace(rest), ":")
	if !ok || strings.TrimSpace(option) != "remote" {
		return false
	}
	remote, trailing, ok := bundleEntryToken(strings.TrimSpace(value))
	return ok && trailing == "" && imageShippedFlatpakRemotes[remote]
}

// flatpakRemoteOption reads a flatpak directive's `remote:` option when the
// options are exactly the form the closed subset accepts and name one of
// the image-shipped remotes. The permissive scan reports a remote only in
// that exact form, so a line the subset rejects never contributes one to
// the entries.
func flatpakRemoteOption(tail string) (string, bool) {
	if tail == "" || !safeFlatpakRemote(tail) {
		return "", false
	}
	_, rest, _ := strings.Cut(tail, ",")
	_, value, _ := strings.Cut(strings.TrimSpace(rest), ":")
	remote, _, _ := bundleEntryToken(strings.TrimSpace(value))
	return remote, true
}

// parseBundleItemLine returns the (kind, name, remote) of a Brewfile line,
// or ok=false when the line is empty, a comment, a continuation, a
// directive Brewfile does not install (tap), or a recognised directive
// whose quoted token cannot be recovered. The remote is empty except for a
// flatpak entry whose options name an image-shipped remote. The scanner is
// permissive on purpose: a Brewfile that ships a misspelt entry must not
// derail the rest of the list, and a Brewfile that quotes a name in single
// quotes reads the same way as one that uses double quotes.
func parseBundleItemLine(raw string) (BundleItemKind, string, string, bool) {
	line := strings.TrimSpace(raw)
	if line == "" || strings.HasPrefix(line, "#") {
		return "", "", "", false
	}
	for _, prefix := range bundleEntryPrefixes {
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		kind, err := classifyBundlePrefix(prefix)
		if err != nil {
			return "", "", "", false
		}
		rest := strings.TrimSpace(strings.TrimPrefix(line, prefix))
		name, tail, ok := bundleEntryToken(rest)
		if !ok || name == "" {
			return "", "", "", false
		}
		remote := ""
		if kind == BundleItemFlatpak {
			remote, _ = flatpakRemoteOption(tail)
		}
		return kind, name, remote, true
	}
	return "", "", "", false
}

func classifyBundlePrefix(prefix string) (BundleItemKind, error) {
	switch prefix {
	case "brew ":
		return BundleItemBrew, nil
	case "cask ":
		return BundleItemCask, nil
	case "flatpak ":
		return BundleItemFlatpak, nil
	case "mas ":
		return BundleItemMas, nil
	case "vscode ":
		return BundleItemVSCode, nil
	default:
		return "", fmt.Errorf("unknown bundle entry prefix %q", prefix)
	}
}

// bundleEntryToken recovers the quoted token of a Brewfile directive and
// whatever follows its closing quote. The tail is what carries a
// directive's options — a tap's `trusted: true`, for one — so the two are
// read together rather than the token alone.
func bundleEntryToken(rest string) (name, tail string, ok bool) {
	if rest == "" {
		return "", "", false
	}
	quote := rest[0]
	if quote != '"' && quote != '\'' {
		return "", "", false
	}
	close := strings.IndexByte(rest[1:], quote)
	if close < 0 {
		return "", "", false
	}
	return rest[1 : 1+close], strings.TrimSpace(rest[1+close+1:]), true
}

// BundleTap is one tap directive in a Brewfile, with the trust the file
// claims for it. A tap directive installs nothing on its own; it declares
// where the collection's other entries come from.
type BundleTap struct {
	Name string
	// Trusted reports the file's `trusted: true` flag. A tap named with
	// `trusted: { formula: [...] }` is not trusted wholesale, so it stays
	// false here and the narrow per-package trust applies instead.
	Trusted bool
}

// BundleTaps parses a Brewfile's tap directives and returns them in source
// order, deduplicated by name. It is a parser of its own because
// BundleContents deliberately drops tap directives: a tap is not an
// installable entry, yet the trust a file claims for one decides how its
// packages may be installed.
//
// A directive that is not a tap, one whose quoted token cannot be recovered,
// and one that does not name an owner/repository pair are skipped silently,
// so a malformed line never derails the rest of the file.
func BundleTaps(path string) ([]BundleTap, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	var taps []BundleTap
	seen := make(map[string]struct{})
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 1024), maxBundleDescriptionBytes)
	for scanner.Scan() {
		tap, ok := parseBundleTapLine(scanner.Text())
		if !ok {
			continue
		}
		if _, dup := seen[tap.Name]; dup {
			continue
		}
		seen[tap.Name] = struct{}{}
		taps = append(taps, tap)
	}
	if err := scanner.Err(); err != nil {
		return taps, err
	}
	return taps, nil
}

// parseBundleTapLine returns the tap a Brewfile line declares, or ok=false
// when the line is not a tap directive or does not name one.
func parseBundleTapLine(raw string) (BundleTap, bool) {
	line := strings.TrimSpace(raw)
	if !strings.HasPrefix(line, "tap ") {
		return BundleTap{}, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(line, "tap "))
	name, tail, ok := bundleEntryToken(rest)
	if !ok {
		return BundleTap{}, false
	}
	// Homebrew's tap syntax is owner/repository. A name without one is
	// not a tap and must not become a trust target.
	if !strings.Contains(name, "/") {
		return BundleTap{}, false
	}
	return BundleTap{Name: name, Trusted: declaresTapTrust(tail)}, true
}

// declaresTapTrust reports whether a tap directive's options claim the tap
// is trusted wholesale. The claim is exactly the `trusted: true` option; a
// `trusted: { formula: [...] }` option names individual packages instead
// and does not trust the tap.
func declaresTapTrust(tail string) bool {
	// A trailing comment is not part of the options. safeBundleLine strips
	// it the same way.
	tail, _, _ = strings.Cut(tail, "#")
	for _, field := range strings.Split(tail, ",") {
		if strings.TrimSpace(field) == "trusted: true" {
			return true
		}
	}
	return false
}

func countBundleItems(path string) (int, error) {
	file, err := os.Open(path)
	if err != nil {
		return 0, err
	}
	defer func() { _ = file.Close() }()

	scanner := bufio.NewScanner(file)
	seen := make(map[BundleItemKind]map[string]struct{})
	count := 0
	for scanner.Scan() {
		kind, name, _, ok := parseBundleItemLine(scanner.Text())
		if !ok {
			continue
		}
		bucket := seen[kind]
		if bucket == nil {
			bucket = make(map[string]struct{})
			seen[kind] = bucket
		}
		if _, dup := bucket[name]; dup {
			continue
		}
		bucket[name] = struct{}{}
		count++
	}
	return count, scanner.Err()
}
