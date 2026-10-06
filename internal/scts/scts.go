// Package scts is the core package implementing the SCTS CLI.
package scts

import (
	"bufio"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/urfave/cli/v3"

	"github.com/splunk/scts/internal/sctsapi"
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

	apiURL := defaultAPIURL
	if v := os.Getenv("SCTS_API_URL"); v != "" {
		apiURL = v
	}

	sctsCLI := sctsCLI{
		configPath:   defaultConfigFile,
		outputFormat: outputFormatText,
		timeout:      defaultTimeoutSeconds,
		apiURL:       apiURL,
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
							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
							}
							return wrapInCommandError(sctsCLI.getVersions(ctx))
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

							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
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

							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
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

							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
							}

							return wrapInCommandError(sctsCLI.listStacks(ctx))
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

							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
							}

							return wrapInCommandError(sctsCLI.getStack(ctx, cmdArgs.id))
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
					if sctsCLI.outputFormat != outputFormatText {
						return fmt.Errorf("login does not support output format: %q", sctsCLI.outputFormat)
					}
					return wrapInCommandError(sctsCLI.login(c.IsSet("config")))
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

func (s *sctsCLI) getVersions(ctx context.Context) error {
	apiClient, err := s.apiClient()
	if err != nil {
		return err
	}

	resp, err := apiClient.ListStackVersionsWithResponse(ctx)
	if err != nil {
		return err
	}

	switch {
	case resp.JSON200 != nil:
		var versions splunkVersionsResult
		for _, version := range resp.JSON200.Versions {
			versions = append(versions,
				splunkVersionResult{
					BuildVersion: version.BuildVersion,
					ReleaseName:  version.ReleaseName,
					Status:       splunkVersionStatus(version.Status),
				},
			)
		}
		if err := writeSlice(s.stdout, s.outputFormat, versions); err != nil {
			return err
		}
	case resp.JSON401 != nil:
		return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
	case resp.JSON403 != nil:
		return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
	case resp.JSON500 != nil:
		return fmt.Errorf("server error: %v", resp.JSON500.Message)
	default:
		return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
	}
	return nil
}

func (s *sctsCLI) createStack(wait bool, version splunkVersion) error {
	return nil // TODO: implement
}

// TODO: how output mode should behave here? Should we disallow --yes when output format != text, or make --yes implicit?
func (s *sctsCLI) deleteStack(id string, wait, confirm bool) error {
	return nil // TODO: implement
}

func (s *sctsCLI) listStacks(ctx context.Context) error {
	apiClient, err := s.apiClient()
	if err != nil {
		return err
	}

	resp, err := apiClient.ListStacksWithResponse(ctx)
	if err != nil {
		return err
	}

	switch {
	case resp.JSON200 != nil:
		var stacks stackListResult
		for _, stack := range resp.JSON200.Stacks {
			stacks = append(stacks, stackSummary{
				CreatedAt:       stack.CreatedAt,
				ID:              stack.Id,
				Name:            stack.Name,
				SplunkVersion:   stack.SplunkVersion,
				State:           stackState(stack.State),
				TerminationDate: stack.TerminationDate,
			})
		}
		if err := writeSlice(s.stdout, s.outputFormat, stacks); err != nil {
			return err
		}
	case resp.JSON401 != nil:
		return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
	case resp.JSON403 != nil:
		return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
	case resp.JSON500 != nil:
		return fmt.Errorf("server error: %v", resp.JSON500.Message)
	default:
		return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
	}

	return nil
}

func (s *sctsCLI) getStack(ctx context.Context, id string) error {
	apiClient, err := s.apiClient()
	if err != nil {
		return err
	}

	resp, err := apiClient.GetStackWithResponse(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case resp.JSON200 != nil:
		stackResp := resp.JSON200

		stack := stackDetail{
			stackSummary: stackSummary{
				CreatedAt:       stackResp.CreatedAt,
				ID:              stackResp.Id,
				Name:            stackResp.Name,
				SplunkVersion:   stackResp.SplunkVersion,
				State:           stackState(stackResp.State),
				TerminationDate: stackResp.TerminationDate,
			},
		}
		if stackResp.StackAccessDetails != nil {
			stack.StackAccessDetails = &stackAccessDetails{
				Username: stackResp.StackAccessDetails.Username,
				URL:      stackResp.StackAccessDetails.Url,
				Password: stackResp.StackAccessDetails.Password,
			}
		}
		if err := writeElement(s.stdout, s.outputFormat, stack); err != nil {
			return err
		}
	case resp.JSON401 != nil:
		return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
	case resp.JSON403 != nil:
		return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
	case resp.JSON404 != nil:
		return fmt.Errorf("not found: %v", resp.JSON404.Message)
	case resp.JSON500 != nil:
		return fmt.Errorf("server error: %v", resp.JSON500.Message)
	default:
		return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
	}

	return nil
}

func (s *sctsCLI) login(overridden bool) error {
	const preamble = `To authenticate, create an access token here:

https://dev.splunk.com/developer-program/keys/

Then paste it below.

Token: `

	if _, err := s.stdout.Write([]byte(preamble)); err != nil {
		return fmt.Errorf("writing to stdout: %w", err)
	}

	reader := bufio.NewReader(s.stdin)
	token, err := reader.ReadString('\n')
	if err != nil {
		_, _ = s.stdout.Write([]byte("\n"))
		return fmt.Errorf("reading from stdin: %w", err)
	}

	token = strings.TrimSpace(token)
	if token == "" {
		return errors.New("empty token, aborting")
	}

	// When using the default config path, create the required directories for the user.
	if !overridden {
		dir := filepath.Dir(s.configPath)
		if err := os.MkdirAll(dir, 0777); err != nil {
			return fmt.Errorf("creating directories: %v: %w", dir, err)
		}
	}

	f, err := os.OpenFile(s.configPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return fmt.Errorf("reading config file: %w", err)
	}
	defer func() { _ = f.Close() }()

	var config fileConfig
	if err := json.UnmarshalDecode(jsontext.NewDecoder(f), &config); err != nil {
		if err != io.EOF {
			return fmt.Errorf("parsing JSON config file %v: %w", s.configPath, err)
		}
		// Empty file, fine to proceed.
	}

	// Swap only a single field, left everything else untouched.
	config.Auth = fileAuthConfig{Token: token}

	// If config is used concurrently by other processes, they could
	// observe an invalid config file being present for a short
	// perioid of time (could happen when someone rotates the secret).
	// For now this is fine, but if that would be a problem we should do the
	// typical temporary file atomic rename technique.
	if err := f.Truncate(0); err != nil {
		return fmt.Errorf("failed emptying config file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("failed emptying config file: %w", err)
	}

	if err := json.MarshalWrite(f, config, jsontext.WithIndent("    ")); err != nil {
		return fmt.Errorf("writing JSON object to config file: %v: %w", s.configPath, err)
	}
	if _, err := f.WriteString("\n"); err != nil {
		return fmt.Errorf("writing JSON object to config file: %v: %w", s.configPath, err)
	}

	abs, err := filepath.Abs(s.configPath)
	if err != nil {
		return fmt.Errorf("getting CWD: %w", err)
	}
	if _, err := fmt.Fprintf(s.stdout, "Successfully stored at: %v\n", abs); err != nil {
		return fmt.Errorf("writing to stdout: %w", err)
	}

	return nil
}
