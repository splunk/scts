package scts

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/urfave/cli/v3"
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

// permTooOpen reports whether perm grants any access to group or other,
// beyond owner read/write. The config file may contain an access token, so
// it should be readable only by its owner.
func permTooOpen(perm os.FileMode) bool {
	return perm&0o077 != 0
}

// loadFileConfig reads and validates the configuration file at path. explicit
// indicates the path was set via --config or SCTS_CONFIG rather than the
// default location; in that case a missing file is an error, since it most
// likely points at a typo'd path. Otherwise a missing file is not an error
// and yields the zero value fileConfig, since no config file has to exist
// at the default location. If the file is readable or writable by anyone
// other than its owner, a warning is written to warn; the file is still
// loaded, since the value of failing shut is unclear when the file might
// only contain a timeout and no secret.
func loadFileConfig(path string, explicit bool, warn io.Writer) (fileConfig, error) {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if explicit {
			return fileConfig{}, fmt.Errorf("config file not found: %s", path)
		}
		return fileConfig{}, nil
	}
	if err != nil {
		return fileConfig{}, fmt.Errorf("reading config file %s: %w", path, err)
	}

	if permTooOpen(info.Mode().Perm()) {
		fmt.Fprintf(warn, "warning: config file %s is readable or writable by others (mode %s); it may contain an access token, consider running `chmod 600 %s`\n", path, info.Mode().Perm(), path)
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

// newConfigCommand builds the `config` subcommand tree for managing the
// configuration file, sharing the force flag destination with s.initConfig.
func newConfigCommand(s *sctsCLI, force *bool) *cli.Command {
	return &cli.Command{
		Name:        "config",
		Description: "configuration file management",
		Usage:       "configuration file management",
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 {
				return fmt.Errorf("unknown config subcommand: %v", c.Args().First())
			}

			// No explicit config subcommand provided, show help menu.
			return cli.ShowSubcommandHelp(c)
		},
		OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
			return err
		},
		Commands: []*cli.Command{
			{
				Name:        "init",
				Description: "create an empty configuration file at the config path",
				Usage:       "create an empty configuration file at the config path",
				Flags: []cli.Flag{
					&cli.BoolFlag{
						Name:        "force",
						Usage:       "overwrite the configuration file if it already exists",
						Destination: force,
					},
				},
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 0 {
						return fmt.Errorf("unexpected argument: %v", c.Args().First())
					}
					return s.initConfig(*force)
				},
				OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
					return err
				},
			},
		},
	}
}

// initConfig creates an empty configuration file at s.configPath, creating
// any missing parent directories. It fails if a file already exists there
// unless force is set.
func (s *sctsCLI) initConfig(force bool) error {
	if !force {
		if _, err := os.Stat(s.configPath); err == nil {
			return fmt.Errorf("config file already exists: %s (use --force to overwrite)", s.configPath)
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("checking config file %s: %w", s.configPath, err)
		}
	}

	if err := os.MkdirAll(filepath.Dir(s.configPath), 0o755); err != nil {
		return fmt.Errorf("creating config directory for %s: %w", s.configPath, err)
	}

	data, err := json.MarshalIndent(fileConfig{}, "", "  ")
	if err != nil {
		return fmt.Errorf("generating config file contents: %w", err)
	}
	data = append(data, '\n')

	if err := os.WriteFile(s.configPath, data, 0o600); err != nil {
		return fmt.Errorf("writing config file %s: %w", s.configPath, err)
	}

	if _, err := fmt.Fprintf(s.stdout, "created config file at %s\n", s.configPath); err != nil {
		return fmt.Errorf("writing to stdout: %w", err)
	}
	return nil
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
