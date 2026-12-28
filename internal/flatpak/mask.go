package flatpak

import (
	"context"
	"errors"
	"log"
	"regexp"
	"strings"
)

// maskListArgs lists one installation's mask patterns. The command must never
// gain a pattern argument: `flatpak mask PATTERN` adds a mask, and this is a
// read path that also runs in dry-run mode.
func maskListArgs(user bool) []string {
	return []string{"mask", installationFlag(user)}
}

// refMetadataArgs reads the deployed metadata of one installed ref.
func refMetadataArgs(user bool, ref string) []string {
	return []string{"info", installationFlag(user), "--show-metadata", ref}
}

// maskGlob is an optional kind, then the characters Flatpak accepts in the
// ID/ARCH/BRANCH segments of a pattern.
var maskGlob = regexp.MustCompile(`^(app/|runtime/)?([-._a-zA-Z0-9*/]+)$`)

// parseMaskPatterns compiles `flatpak mask` output into matchers for full
// KIND/ID/ARCH/BRANCH refs, following flatpak_filter_glob_to_regexp in
// Flatpak's common/flatpak-utils.c: `*` stays within one segment, and an
// omitted or empty segment matches anything. A line Flatpak would not accept
// as a pattern is skipped, as Flatpak skips it when matching.
func parseMaskPatterns(output string) []*regexp.Regexp {
	const anySegment = `[-._a-zA-Z0-9]*`
	var masks []*regexp.Regexp
	for _, line := range strings.Split(output, "\n") {
		match := maskGlob.FindStringSubmatch(strings.TrimSpace(line))
		if match == nil {
			continue
		}
		// Flatpak adds nothing after a trailing slash, so such a rule matches no real ref.
		if strings.HasSuffix(match[2], "/") {
			continue
		}
		segments := strings.Split(match[2], "/")
		if len(segments) > 3 {
			continue
		}
		kind := match[1]
		if kind == "" {
			kind = "(?:app|runtime)/"
		}
		for len(segments) < 3 {
			segments = append(segments, "")
		}
		for i, segment := range segments {
			if segment == "" {
				segments[i] = anySegment
				continue
			}
			segments[i] = strings.ReplaceAll(regexp.QuoteMeta(segment), `\*`, anySegment)
		}
		masks = append(masks, regexp.MustCompile("^"+kind+strings.Join(segments, "/")+"$"))
	}
	return masks
}

func refMasked(masks []*regexp.Regexp, ref string) bool {
	for _, mask := range masks {
		if mask.MatchString(ref) {
			return true
		}
	}
	return false
}

// parseRefMetadata returns a deployed ref's kind, and the full ref it extends
// when it is an extension such as `.Locale`.
func parseRefMetadata(output string) (kind Kind, extensionOf string) {
	group := ""
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			group = line
			switch group {
			case "[Application]":
				kind = KindApplication
			case "[Runtime]":
				kind = KindRuntime
			}
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if ok && group == "[ExtensionOf]" && strings.TrimSpace(key) == "ref" {
			extensionOf = strings.TrimSpace(value)
		}
	}
	return kind, extensionOf
}

// dropMaskedUpdates removes the updates `flatpak update` skips because the
// user holds them with `flatpak mask`: a ref matching a mask of the same
// installation, or an extension of such a ref. It costs one read when nothing
// is masked. A failed read keeps the updates it could not judge, since it is
// not evidence that they are held; only cancellation or a missing flatpak is
// returned as an error.
func dropMaskedUpdates(ctx context.Context, updates []UpdateInfo, user bool) ([]UpdateInfo, error) {
	fatal := func(err error) bool {
		var notFound *NotFoundError
		return ctx.Err() != nil || errors.As(err, &notFound)
	}

	output, err := readCtx(ctx, maskListArgs(user)...)
	if err != nil {
		if fatal(err) {
			return nil, err
		}
		log.Printf("flatpak: cannot read masks to filter held updates: %v", err)
		return updates, nil
	}
	masks := parseMaskPatterns(output)
	if len(masks) == 0 {
		return updates, nil
	}

	var kept []UpdateInfo
	for _, update := range updates {
		if update.ApplicationID == "" || update.Arch == "" || update.Branch == "" {
			kept = append(kept, update)
			continue
		}
		ref := update.UpdateRef()
		app := refMasked(masks, string(KindApplication)+"/"+ref)
		runtime := refMasked(masks, string(KindRuntime)+"/"+ref)
		if app && runtime {
			continue
		}
		// The update list names neither the ref's kind nor its parent.
		metadata, err := readCtx(ctx, refMetadataArgs(user, ref)...)
		if err != nil {
			if fatal(err) {
				return nil, err
			}
			log.Printf("flatpak: cannot read metadata of %s to check whether its update is held: %v", ref, err)
			kept = append(kept, update)
			continue
		}
		kind, extensionOf := parseRefMetadata(metadata)
		if (kind == KindApplication && app) || (kind == KindRuntime && runtime) ||
			(extensionOf != "" && refMasked(masks, extensionOf)) {
			continue
		}
		kept = append(kept, update)
	}
	return kept, nil
}
