// Package anticheat runs the image's Easy Anti-Cheat readiness report. The
// report comes from the image's Secure Boot tool, which only reads and needs
// no authorization; images without that tool offer no check.
package anticheat

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"
)

// Tool is one image's report command.
type Tool struct {
	Path string
	Args []string
}

var tools = []Tool{
	{Path: "/usr/libexec/dakota-secure-boot", Args: []string{"check"}},
	{Path: "/usr/libexec/utah-secure-boot", Args: []string{"anticheat"}},
}

// Find returns this image's report command.
func Find() (Tool, bool) { return find(tools) }

func find(candidates []Tool) (Tool, bool) {
	for _, tool := range candidates {
		info, err := os.Stat(tool.Path)
		if err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0 {
			return tool, true
		}
	}
	return Tool{}, false
}

// Run returns the report as plain text. A tool that exits non-zero after
// printing has still reported, so its output wins over its status.
func Run(ctx context.Context, tool Tool) (string, error) {
	out, err := exec.CommandContext(ctx, tool.Path, tool.Args...).CombinedOutput()
	report := plain(string(out))
	if report != "" {
		return report, nil
	}
	if err == nil {
		err = fmt.Errorf("%s printed nothing", tool.Path)
	}
	return "", err
}

var escapes = regexp.MustCompile("\x1b(\\[[0-9;?]*[A-Za-z]|\\([A-Za-z0-9])")

func plain(text string) string {
	return strings.TrimSpace(escapes.ReplaceAllString(text, ""))
}
