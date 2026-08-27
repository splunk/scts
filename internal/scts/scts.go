// Package scts is the core package implementing the SCTS CLI.
package scts

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"

	"github.com/urfave/cli/v3"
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
		debug   bool
		force   bool

		wait          bool
		splunkVersion splunkVersion
		yes           bool
	}{
		splunkVersion: splunkVersionLatest,
	}

	var cmdArgs = struct {
		id string
	}{}

	apiURL, apiURLSet := os.LookupEnv("SCTS_API_URL")

	sctsCLI := sctsCLI{
		configPath:   defaultConfigFile,
		outputFormat: outputFormatText,
		apiURL:       apiURL,
		stdin:        stdin,
		stdout:       stdout,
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
				Name:        "output",
				Usage:       fmt.Sprintf("output format: %v", outputFormats),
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
					"request timeout in seconds, 0-%d; 0 means no timeout; falls back to the config file value, then to no timeout",
					maxTimeoutSeconds,
				),
				Sources:     cli.EnvVars("SCTS_TIMEOUT"),
				Destination: &flags.timeout,
				Validator:   validateTimeout,
			},
			&cli.BoolFlag{
				Name:        "debug",
				Usage:       "run CLI in debug mode",
				Destination: &flags.debug,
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
			if c.Args().First() == "config" {
				// The `config` subcommand manages the configuration file itself
				// (e.g. creating a missing one), so it must not be blocked by
				// config-loading errors.
				return ctx, nil
			}

			fileCfg, err := loadFileConfig(sctsCLI.configPath, c.IsSet("config"), stderr)
			if err != nil {
				return ctx, err
			}

			sctsCLI.timeout = resolveTimeout(c.IsSet("timeout"), flags.timeout, fileCfg.Timeout)

			token, tokenSet := os.LookupEnv("SCTS_TOKEN")
			sctsCLI.token = resolveToken(tokenSet, token, fileCfg.Auth.Token)

			if flags.debug {
				printDebugConfig(stderr, &sctsCLI, args, fileCfg, tokenSet, apiURLSet)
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
							return sctsCLI.getVersions()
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
							return sctsCLI.createStack(flags.wait, flags.splunkVersion)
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

							return sctsCLI.deleteStack(cmdArgs.id, flags.wait, !flags.yes)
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
							return sctsCLI.listStacks()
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

							return sctsCLI.getStack(cmdArgs.id)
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
					return sctsCLI.login()
				},
				OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
					return err
				},
			},
			newConfigCommand(&sctsCLI, &flags.force),
		},
	}

	if err := cmd.Run(ctx, args); err != nil {
		_, _ = fmt.Fprintf(stderr, "%v\n", err)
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
