package generate

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

// ExistingServices returns the service names in the compose.yml already in
// buildDir, i.e. what the last generate put in the stack. A missing file
// (first run on this machine) is an empty set, not an error; an unparseable
// one is an error, so a caller never mistakes it for an empty stack.
func ExistingServices(buildDir string) (map[string]bool, error) {
	path := filepath.Join(buildDir, "compose.yml")
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	var doc struct {
		Services map[string]yaml.Node `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	names := make(map[string]bool, len(doc.Services))
	for name := range doc.Services {
		names[name] = true
	}
	return names, nil
}
