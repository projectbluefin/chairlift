package installcheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// TestCosignInstallStepsPinCosignRelease requires every cosign-installer step
// to name the cosign version it installs. Without cosign-release the installer
// picks its own default, which can lag behind cosign's releases.
func TestCosignInstallStepsPinCosignRelease(t *testing.T) {
	var files []string
	for _, pattern := range []string{
		".github/workflows/*.yml",
		".github/workflows/*.yaml",
		".github/actions/*/action.yml",
		".github/actions/*/action.yaml",
	} {
		matches, err := filepath.Glob(filepath.Join(RepoRoot(), pattern))
		if err != nil {
			t.Fatalf("glob %s: %v", pattern, err)
		}
		files = append(files, matches...)
	}

	installSteps := 0
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read %s: %v", path, err)
		}
		var document yaml.Node
		if err := yaml.Unmarshal(data, &document); err != nil {
			t.Fatalf("parse %s: %v", path, err)
		}

		var inspect func(*yaml.Node)
		inspect = func(node *yaml.Node) {
			if node.Kind == yaml.MappingNode {
				var step struct {
					Uses string               `yaml:"uses"`
					With map[string]yaml.Node `yaml:"with"`
				}
				// Mappings that are not steps may not decode; they have no
				// string uses value and are skipped.
				if err := node.Decode(&step); err == nil && strings.HasPrefix(step.Uses, "sigstore/cosign-installer@") {
					installSteps++
					if step.With["cosign-release"].Value == "" {
						t.Errorf("%s:%d: cosign-installer step must set cosign-release", path, node.Line)
					}
				}
			}
			for _, child := range node.Content {
				inspect(child)
			}
		}
		inspect(&document)
	}
	if installSteps == 0 {
		t.Fatal("no cosign-installer step found in workflows or composite actions")
	}
}
