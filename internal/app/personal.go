package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"

	"github.com/cheatdroit/zapssh/internal/config"
	"github.com/cheatdroit/zapssh/internal/inventory"
)

// personalPath is the list of servers kept only on this computer, beside the
// settings file. It holds no secrets.
func personalPath() (string, error) {
	p, err := config.Path()
	return filepath.Join(filepath.Dir(p), "servers.yaml"), err
}

func loadPersonal() (map[string]inventory.Server, error) {
	path, err := personalPath()
	if err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]inventory.Server{}, nil
	}
	if err != nil {
		return nil, err
	}
	// Convert to JSON so both lists go through the same checks.
	var doc map[string]any
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	servers, err := inventory.Parse(inventory.Personal, raw)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return servers, nil
}

func savePersonal(servers map[string]inventory.Server) error {
	path, err := personalPath()
	if err != nil {
		return err
	}
	raw, err := inventory.Encode(servers)
	if err != nil {
		return err
	}
	if _, err := inventory.Parse(inventory.Personal, raw); err != nil {
		return err
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return err
	}
	data, err := yaml.Marshal(doc)
	if err != nil {
		return err
	}
	return config.WritePrivate(path, data)
}
