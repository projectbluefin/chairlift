package devtools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/projectbluefin/chairlift/internal/dryrun"
)

const containerToolsExtension = "ms-azuretools.vscode-containers"

// EditorKind identifies a supported code editor on the Developer Mode screen.
type EditorKind string

const (
	// EditorVSCode is native Microsoft Visual Studio Code (code).
	EditorVSCode EditorKind = "vscode"
	// EditorVSCodium is VSCodium (codium).
	EditorVSCodium EditorKind = "vscodium"
	// EditorAntigravity is Google Antigravity (antigravity / com.google.Antigravity).
	EditorAntigravity EditorKind = "antigravity"
)

type editorSpec struct {
	kind        EditorKind
	displayName string
	binary      string
	flatpakID   string
	extensions  []string
}

var editorSpecs = []editorSpec{
	{
		kind:        EditorVSCode,
		displayName: "Visual Studio Code",
		binary:      "code",
		extensions:  vsCodeExtensions[:],
	},
	{
		kind:        EditorVSCodium,
		displayName: "VSCodium",
		binary:      "codium",
		extensions:  []string{containerToolsExtension},
	},
	{
		kind:        EditorAntigravity,
		displayName: "Antigravity",
		binary:      "antigravity",
		flatpakID:   "com.google.Antigravity",
		extensions:  []string{containerToolsExtension},
	},
}

var editorExecutable = executable

func lookupEditorSpec(kind EditorKind) (editorSpec, error) {
	for _, spec := range editorSpecs {
		if spec.kind == kind {
			return spec, nil
		}
	}
	return editorSpec{}, fmt.Errorf("unsupported editor %q", kind)
}

func resolveEditorCommand(ctx context.Context, spec editorSpec) (program string, prefix []string, err error) {
	if exe := editorExecutable(spec.binary); exe != "" {
		return exe, nil, nil
	}
	if spec.flatpakID != "" {
		if flatpakExe := editorExecutable("flatpak"); flatpakExe != "" {
			if _, infoErr := command(ctx, false, flatpakExe, "info", spec.flatpakID); infoErr == nil {
				return flatpakExe, []string{"run", spec.flatpakID}, nil
			}
		}
	}
	return "", nil, fmt.Errorf("%s (%s) is not installed", spec.displayName, spec.binary)
}

func hasExtension(installed []string, target string) bool {
	return slices.ContainsFunc(installed, func(s string) bool {
		return strings.EqualFold(s, target)
	})
}

// SetupEditor installs the target Bluefin extensions for the given editor.
// For Visual Studio Code this delegates to SetupVSCode, which also seeds
// default settings and records the setup_versioning.json marker.
func SetupEditor(ctx context.Context, kind EditorKind, progress func(string)) error {
	if kind == EditorVSCode {
		return SetupVSCode(ctx, progress)
	}
	spec, err := lookupEditorSpec(kind)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	program, prefix, err := resolveEditorCommand(ctx, spec)
	if err != nil {
		return err
	}
	var installed []string
	if !dryrun.Enabled() {
		args := append(slices.Clone(prefix), "--list-extensions")
		output, err := command(ctx, false, program, args...)
		if err != nil {
			return err
		}
		installed = strings.Fields(output)
	}
	for _, ext := range spec.extensions {
		if hasExtension(installed, ext) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if progress != nil {
			progress(fmt.Sprintf("Installing %s extension %s…", spec.displayName, ext))
		}
		args := append(slices.Clone(prefix), "--install-extension", ext)
		if _, err := command(ctx, true, program, args...); err != nil {
			return err
		}
	}
	return nil
}
