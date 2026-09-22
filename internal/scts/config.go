package scts

import (
	"encoding/json"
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

// defaultTimeoutSeconds is used when no timeout is set via flag, environment
// variable or config file.
const defaultTimeoutSeconds = 30

// defaultAPIURL is the production SCTS API base URL, used unless overridden
// by SCTS_API_URL. SCTS_API_URL is an internal-only override for testing
// against staging/playground/local environments and must not be surfaced in
// error messages or public docs.
const defaultAPIURL = "https://scts.dev.splunk.com"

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
	Timeout *int           `json:"timeout,omitzero"`
}

type fileAuthConfig struct {
	Token string `json:"token"`
}

// loadFileConfig reads and validates the configuration file at path. A
// missing file is reported as an error satisfying errors.Is(err,
// os.ErrNotExist); callers decide whether that's fatal, since the default
// config path is allowed to not exist while an explicitly requested one
// (via --config or SCTS_CONFIG) is not.
func loadFileConfig(path string) (fileConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return fileConfig{}, fmt.Errorf("reading config file %s: %w", path, err)
	}

	var cfg fileConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return fileConfig{}, fmt.Errorf("parsing config file %s: %w", path, err)
	}

	if cfg.Timeout != nil && (*cfg.Timeout < 0 || *cfg.Timeout > maxTimeoutSeconds) {
		return fileConfig{}, fmt.Errorf("invalid timeout in config file %s: %d: must be between 0 and %d", path, *cfg.Timeout, maxTimeoutSeconds)
	}

	return cfg, nil
}
