// Package scts is the core package implementing the SCTS CLI.
package scts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/splunk/scts/internal/scts/internal/sctsapi"
)

func init() {
	// When --help is passed alongside a positional argument (e.g. `stack get myid --help`),
	// urfave/cli mistakenly treats the positional arg as a subcommand name and fails with
	// "No help topic for 'myid'". Override ShowCommandHelp to fall back to showing the
	// command's own help when the requested name is not an actual subcommand.
	cli.ShowCommandHelp = func(ctx context.Context, c *cli.Command, name string) error {
		for _, sub := range c.Commands {
			if sub.HasName(name) {
				return cli.DefaultShowCommandHelp(ctx, c, name)
			}
		}
		return cli.ShowSubcommandHelp(c)
	}
}

func Run(
	ctx context.Context,
	version string,
	args []string,
	stdin io.Reader,
	stdout io.Writer,
	stderr io.Writer,
	httpClient *http.Client,
) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "missing args")
		return 1
	}

	name := args[0]

	defaultConfigFile, err := userConfigFile()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "failed localizing default config path: %v\n", err)
		return 1
	}

	var flags = struct {
		version bool
		timeout int

		wait          bool
		splunkVersion splunkVersion
		yes           bool
	}{
		splunkVersion: splunkVersionLatest,
	}

	var cmdArgs = struct {
		id string
	}{}

	sctsCLI := sctsCLI{
		configPath:   defaultConfigFile,
		outputFormat: outputFormatText,
		timeout:      defaultTimeoutSeconds,
		apiURL:       os.Getenv("SCTS_API_URL"),
		stdin:        stdin,
		stdout:       stdout,
		httpClient:   httpClient,
	}

	cmd := &cli.Command{
		Name:        name,
		Usage:       "SCTS CLI",
		Description: "SCTS CLI",
		Version:     version,
		Writer:      stdout,
		ErrWriter:   stderr,
		Flags: []cli.Flag{
			&cli.BoolFlag{
				Name:        "version",
				Usage:       "print the SCTS CLI version",
				Local:       true,
				Destination: &flags.version,
			},
			&cli.StringFlag{
				Name:        "config",
				Usage:       "SCTS global configuration file",
				Sources:     cli.EnvVars("SCTS_CONFIG"),
				DefaultText: sctsCLI.configPath,
				Value:       sctsCLI.configPath,
				Destination: &sctsCLI.configPath,
			},
			&cli.StringFlag{
				Name: "output",
				Usage: fmt.Sprintf("output format: %v\n", outputFormats) +
					"JSON output is backward-compatible and intended for programmatic use.\n" +
					"Text output is intended for human use and the format may change over time.",
				Sources:     cli.EnvVars("SCTS_OUTPUT"),
				DefaultText: string(sctsCLI.outputFormat),
				Value:       string(sctsCLI.outputFormat),
				Destination: (*string)(&sctsCLI.outputFormat),
				Validator: func(s string) error {
					if !outputFormat(s).IsValid() {
						return fmt.Errorf("invalid output mode: %q", s)
					}
					return nil
				},
			},
			&cli.IntFlag{
				Name: "timeout",
				Usage: fmt.Sprintf(
					"request timeout in seconds, 0-%d; 0 means no timeout",
					maxTimeoutSeconds,
				),
				Sources:     cli.EnvVars("SCTS_TIMEOUT"),
				DefaultText: fmt.Sprintf("%d", defaultTimeoutSeconds),
				Destination: &flags.timeout,
				Validator: func(seconds int) error {
					if seconds < 0 || seconds > maxTimeoutSeconds {
						return fmt.Errorf("invalid timeout: %d: must be between 0 and %d", seconds, maxTimeoutSeconds)
					}
					return nil
				},
			},
		},
		Action: func(ctx context.Context, c *cli.Command) error {
			if c.Args().Len() != 0 {
				return fmt.Errorf("unknown global subcommand: %v", c.Args().First())
			}

			if flags.version {
				_, err := fmt.Fprintf(stdout, "version: %v\n", version)
				if err != nil {
					return fmt.Errorf("writing to stdout: %w", err)
				}
				return nil
			}

			// No explicit subcomand provided, show help menu.
			return cli.ShowAppHelp(c)
		},
		OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
			return err
		},
		Before: func(ctx context.Context, c *cli.Command) (context.Context, error) {
			fileCfg, err := loadFileConfig(sctsCLI.configPath)
			if errors.Is(err, os.ErrNotExist) {
				if c.IsSet("config") {
					return ctx, fmt.Errorf("config file not found: %s", sctsCLI.configPath)
				}
				err = nil
			}
			if err != nil {
				return ctx, err
			}

			switch {
			case c.IsSet("timeout"):
				sctsCLI.timeout = flags.timeout
			case fileCfg.Timeout != nil:
				sctsCLI.timeout = *fileCfg.Timeout
			}

			if token, ok := os.LookupEnv("SCTS_TOKEN"); ok {
				sctsCLI.token = token
			} else {
				sctsCLI.token = fileCfg.Auth.Token
			}

			return ctx, nil
		},
		Commands: []*cli.Command{
			{
				Name:        "stack",
				Description: "stack management",
				Usage:       "stack management",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 0 {
						return fmt.Errorf("unknown stack subcommand: %v", c.Args().First())
					}

					// No explicit stack subcomand provided, show help menu.
					return cli.ShowSubcommandHelp(c)
				},
				OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
					return err
				},
				Commands: []*cli.Command{
					{
						Name:        "versions",
						Description: "list all supported stack versions",
						Usage:       "list all supported stack versions",
						Action: func(ctx context.Context, c *cli.Command) error {
							if c.Args().Len() != 0 {
								return fmt.Errorf("unexpected argument: %v", c.Args().First())
							}
							return wrapInCommandError(sctsCLI.getVersions())
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
					{
						Name:        "create",
						Description: "create stack",
						Usage:       "create stack",
						Flags: []cli.Flag{
							&cli.BoolFlag{
								Name:        "wait",
								Usage:       "block until the stack is fully provisioned",
								Destination: &flags.wait,
							},
							&cli.StringFlag{
								Name: "splunk-version",
								Usage: fmt.Sprintf(
									"stack version to provision; %v, %v or version returned by `%v stack versions`",
									splunkVersionLatest,
									splunkVersionLatestUnreleased,
									name,
								),
								DefaultText: string(splunkVersionLatest),
								Value:       string(flags.splunkVersion),
								Destination: (*string)(&flags.splunkVersion),
							},
						},
						Action: func(ctx context.Context, c *cli.Command) error {
							if c.Args().Len() != 0 {
								return fmt.Errorf("unexpected argument: %v", c.Args().First())
							}
							return wrapInCommandError(sctsCLI.createStack(flags.wait, flags.splunkVersion))
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
					{
						Name:        "delete",
						Description: "delete stack",
						Usage:       "delete stack",
						Flags: []cli.Flag{
							&cli.BoolFlag{
								Name:        "wait",
								Usage:       "block until the stack is fully deleted",
								Destination: &flags.wait,
							},
							&cli.BoolFlag{
								Name:        "yes",
								Usage:       "do not ask for confirmation",
								Destination: &flags.yes,
							},
						},
						Arguments: []cli.Argument{
							&cli.StringArg{
								Name:        "id",
								UsageText:   "{stack-id}",
								Destination: &cmdArgs.id,
							},
						},
						Action: func(ctx context.Context, c *cli.Command) error {
							if c.Args().Len() != 0 {
								return fmt.Errorf("unexpected argument: %v", c.Args().First())
							}

							if cmdArgs.id == "" {
								return fmt.Errorf("missing stack-id argument")
							}

							return wrapInCommandError(sctsCLI.deleteStack(cmdArgs.id, flags.wait, !flags.yes))
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
					{
						Name:        "list",
						Description: "list all stacks",
						Usage:       "list all stacks",
						Action: func(ctx context.Context, c *cli.Command) error {
							if c.Args().Len() != 0 {
								return fmt.Errorf("unexpected argument: %v", c.Args().First())
							}
							return wrapInCommandError(sctsCLI.listStacks())
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
					{
						Name:        "get",
						Description: "get stack identified by id",
						Usage:       "get stack identified by id",
						Arguments: []cli.Argument{
							&cli.StringArg{
								Name:        "id",
								UsageText:   "{stack-id}",
								Destination: &cmdArgs.id,
							},
						},
						Action: func(ctx context.Context, c *cli.Command) error {
							if c.Args().Len() != 0 {
								return fmt.Errorf("unexpected argument: %v", c.Args().First())
							}

							if cmdArgs.id == "" {
								return fmt.Errorf("missing stack-id argument")
							}

							return wrapInCommandError(sctsCLI.getStack(cmdArgs.id))
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
				},
			},
			{
				Name:        "login",
				Description: "login",
				Usage:       "login",
				Action: func(ctx context.Context, c *cli.Command) error {
					if c.Args().Len() != 0 {
						return fmt.Errorf("unexpected argument: %v", c.Args().First())
					}
					return wrapInCommandError(sctsCLI.login())
				},
				OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
					return err
				},
			},
		},
	}

	if err := cmd.Run(ctx, args); err != nil {
		_ = writeError(stderr, sctsCLI.outputFormat, err)
		return 1
	}

	return 0
}

type sctsCLI struct {
	configPath   string
	outputFormat outputFormat
	timeout      int
	token        string
	apiURL       string
	stdin        io.Reader
	stdout       io.Writer
	httpClient   *http.Client
}

// apiClient builds an SCTS API client from the CLI's resolved config: auth
// token, timeout, API base URL and underlying HTTP client.
func (s *sctsCLI) apiClient() (*sctsapi.ClientWithResponses, error) {
	if s.apiURL == "" {
		return nil, fmt.Errorf("no API base URL configured; set SCTS_API_URL")
	}

	// Reuse the caller's Transport/CheckRedirect/Jar, but apply the resolved
	// timeout on a copy so we don't mutate a shared *http.Client (e.g.
	// http.DefaultClient).
	httpClient := &http.Client{
		Transport:     s.httpClient.Transport,
		CheckRedirect: s.httpClient.CheckRedirect,
		Jar:           s.httpClient.Jar,
		Timeout:       time.Duration(s.timeout) * time.Second,
	}

	c, err := sctsapi.NewClientWithResponses(s.apiURL,
		sctsapi.WithHTTPClient(httpClient),
		sctsapi.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+s.token)
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("creating scts api client: %w", err)
	}
	return c, nil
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

func (s *sctsCLI) getVersions() error {
	if err := s.requireToken(); err != nil {
		return err
	}
	return nil // TODO: implement
}

func (s *sctsCLI) createStack(wait bool, version splunkVersion) error {
	if err := s.requireToken(); err != nil {
		return err
	}
	return nil // TODO: implement
}

// TODO: how output mode should behave here? Should we disallow --yes when output format != text, or make --yes implicit?
func (s *sctsCLI) deleteStack(id string, wait, confirm bool) error {
	if err := s.requireToken(); err != nil {
		return err
	}
	return nil // TODO: implement
}

func (s *sctsCLI) listStacks() error {
	if err := s.requireToken(); err != nil {
		return err
	}
	return nil // TODO: implement
}

func (s *sctsCLI) getStack(id string) error {
	if err := s.requireToken(); err != nil {
		return err
	}
	return nil // TODO: implement
}

func (s *sctsCLI) login() error {
	return nil // TODO: implement
}
