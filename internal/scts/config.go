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

// maxTimeoutSeconds bounds the request timeout accepted from any source
// (flag, environment variable or config file), to catch typos such as an
// extra digit rather than silently accepting an unreasonable value.
const maxTimeoutSeconds = 3600

// validateTimeout reports whether seconds is a valid request timeout.
func validateTimeout(seconds int) error {
	if seconds < 0 || seconds > maxTimeoutSeconds {
		return fmt.Errorf("invalid timeout: %d: must be between 0 and %d", seconds, maxTimeoutSeconds)
	}
	return nil
}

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

// loadFileConfig reads and validates the configuration file at path. explicit
// indicates the path was set via --config or SCTS_CONFIG rather than the
// default location; in that case a missing file is an error, since it most
// likely points at a typo'd path. Otherwise a missing file is not an error
// and yields the zero value fileConfig, since no config file has to exist
// at the default location.
func loadFileConfig(path string, explicit bool) (fileConfig, error) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if explicit {
			return fileConfig{}, fmt.Errorf("config file not found: %s", path)
		}
		return fileConfig{}, nil
	}
	if err != nil {
		return fileConfig{}, fmt.Errorf("reading config file %s: %w", path, err)
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fileConfig{}, fmt.Errorf("reading config file %s: %w", path, err)
	}

	var cfg fileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fileConfig{}, fmt.Errorf("parsing config file %s: %w", path, err)
	}

	if cfg.Timeout != nil {
		if err := validateTimeout(*cfg.Timeout); err != nil {
			return fileConfig{}, fmt.Errorf("invalid timeout in config file %s: %w", path, err)
		}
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

// requireToken returns an error if no access token has been resolved from
// SCTS_TOKEN or the config file's auth.token. The error message never
// includes the token value.
func (s *sctsCLI) requireToken() error {
	if s.token == "" {
		return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
	}
	return nil
}
