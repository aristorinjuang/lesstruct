package capability

import (
	"fmt"
	"os"

	"github.com/BurntSushi/toml"
)

// ParseManifest parses a TOML capability manifest from bytes.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := toml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}

	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("validating manifest: %w", err)
	}

	return &m, nil
}

// LoadManifest reads a TOML capability manifest from the given path.
// Returns nil, nil if the file does not exist (missing manifest = no capabilities).
func LoadManifest(path string) (*Manifest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading manifest %q: %w", path, err)
	}

	m, err := ParseManifest(data)
	if err != nil {
		return nil, fmt.Errorf("loading manifest %s: %w", path, err)
	}

	return m, nil
}