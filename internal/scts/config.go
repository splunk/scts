package scts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

const configDir = "scts"
const configFilename = "scts.json"

// for test purposes, since [os.UserConfigDir] is os-dependent.
var userConfigDir = os.UserConfigDir

func userConfigFile() (string, error) {
	dir, err := userConfigDir()
	if err != nil {
		return "", fmt.Errorf("determining user configuration dir: %v", err)
	}
	return filepath.Join(dir, configDir, configFilename), nil
}

type fileConfig struct {
	Auth    fileAuthConfig `json:"auth"`
	Timeout *int           `json:"timeout"`
}

type fileAuthConfig struct {
	Token string `json:"token"`
}

func loadFileConfig(path string) (fileConfig, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileConfig{}, nil
	}
	if err != nil {
		return fileConfig{}, fmt.Errorf("reading config file %s: %w", path, err)
	}

	var cfg fileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fileConfig{}, fmt.Errorf("parsing config file %s: %w", path, err)
	}

	if cfg.Timeout != nil && *cfg.Timeout < 0 {
		return fileConfig{}, fmt.Errorf("invalid timeout in config file %s: must be >= 0", path)
	}

	return cfg, nil
}

func resolveTimeout(cliSet bool, cliValue int, fileValue *int) int {
	if cliSet {
		return cliValue
	}
	if fileValue != nil {
		return *fileValue
	}
	return 0
}

func resolveToken(envSet bool, envValue, fileValue string) string {
	if envSet {
		return envValue
	}
	return fileValue
}
