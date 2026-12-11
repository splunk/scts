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
	"runtime"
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
		version:      version,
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
					//nolint:dupl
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
									"stack version to provision; %v, %v, %v or version returned by `%v stack versions`",
									splunkVersionLatest,
									splunkVersionBeta,
									splunkVersionBetaThenLatest,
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

							return wrapInCommandError(sctsCLI.createStack(ctx, flags.wait, flags.splunkVersion))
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
								Usage:       "do not ask for confirmation in text output mode",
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
							if flags.yes && sctsCLI.outputFormat != outputFormatText {
								return fmt.Errorf("--yes not supported with json output format")
							}

							if sctsCLI.token == "" {
								return fmt.Errorf("no access token configured; set SCTS_TOKEN or run `scts login`")
							}

							confirm := !flags.yes && sctsCLI.outputFormat == outputFormatText
							return wrapInCommandError(sctsCLI.deleteStack(ctx, cmdArgs.id, flags.wait, confirm))
						},
						OnUsageError: func(ctx context.Context, cmd *cli.Command, err error, isSubcommand bool) error {
							return err
						},
					},
					//nolint:dupl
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
	version      string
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

	runtimeVersion := strings.TrimPrefix(runtime.Version(), "go")
	// remove the parentheses around versions such as (devel)
	cliVersion := strings.Trim(s.version, "()")
	userAgent := fmt.Sprintf("scts-cli/%s go/%s", cliVersion, runtimeVersion)

	c, err := sctsapi.NewClientWithResponses(s.apiURL,
		sctsapi.WithHTTPClient(httpClient),
		sctsapi.WithRequestEditorFn(func(ctx context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+s.token)
			req.Header.Set("User-Agent", userAgent)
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

const fallbackPollInterval = time.Minute * 5 // Used in case of no Retry-After header, instead of returning an error.

func (s *sctsCLI) createStack(ctx context.Context, wait bool, version splunkVersion) error {
	apiClient, err := s.apiClient()
	if err != nil {
		return err
	}

	var req sctsapi.CreateStackRequest
	switch version {
	case splunkVersionLatest:
		req.SplunkVersion = nil // Use latest stable.
	case splunkVersionBeta, splunkVersionBetaThenLatest:
		resp, err := apiClient.ListStackVersionsWithResponse(ctx)
		if err != nil {
			return err
		}
		switch {
		case resp.JSON200 != nil:
			if len(resp.JSON200.Versions) == 0 {
				return errors.New("SCTS API did not return any supported stack versions")
			}
			if resp.JSON200.Versions[0].Status == sctsapi.Unreleased {
				req.SplunkVersion = &resp.JSON200.Versions[0].BuildVersion // Beta release available, use it.
			} else if version == splunkVersionBetaThenLatest {
				req.SplunkVersion = nil // No beta release avail at this time, request latest stable version.
			} else {
				return commandError{
					err:       fmt.Errorf("no beta release available at this time"),
					errorCode: errorCodeBetaReleaseUnavail,
				}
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
	default:
		req.SplunkVersion = new(string(version)) // Explicit version requested.
	}

	resp, err := apiClient.CreateStackWithResponse(ctx, req)
	if err != nil {
		return err
	}

	switch {
	case resp.JSON202 != nil:
		summary := stackSummary{
			ID:              resp.JSON202.Id,
			Name:            resp.JSON202.Name,
			SplunkVersion:   resp.JSON202.SplunkVersion,
			State:           stackState(resp.JSON202.State),
			CreatedAt:       resp.JSON202.CreatedAt,
			TerminationDate: resp.JSON202.TerminationDate,
		}
		if !wait {
			return writeElement(s.stdout, s.outputFormat, summary)
		}

		if s.outputFormat == outputFormatText && summary.State == stackStateCreating {
			if _, err = io.WriteString(s.stdout, "Stack creation scheduled\n"); err != nil {
				return err
			}
			if err := writeElement(s.stdout, outputFormatText, summary); err != nil {
				return err
			}
			if _, err = io.WriteString(s.stdout, "Waiting for stack to be in RUNNING state\n"); err != nil {
				return err
			}
		}

		queryStackDetail := func(id string) (stackDetail, time.Duration, error) {
			resp, err := apiClient.GetStackWithResponse(ctx, id)
			if err != nil {
				return stackDetail{}, 0, err
			}
			switch {
			case resp.JSON200 != nil:
				detail := stackDetail{
					stackSummary: stackSummary{
						ID:              resp.JSON200.Id,
						Name:            resp.JSON200.Name,
						SplunkVersion:   resp.JSON200.SplunkVersion,
						State:           stackState(resp.JSON200.State),
						CreatedAt:       resp.JSON200.CreatedAt,
						TerminationDate: resp.JSON200.TerminationDate,
					},
				}
				if resp.JSON200.StackAccessDetails != nil {
					detail.StackAccessDetails = &stackAccessDetails{
						URL:      resp.JSON200.StackAccessDetails.Url,
						Username: resp.JSON200.StackAccessDetails.Username,
						Password: resp.JSON200.StackAccessDetails.Password,
					}
				}
				if resp.Headers200 != nil && resp.Headers200.RetryAfter != nil {
					return detail, time.Duration(*resp.Headers200.RetryAfter) * time.Second, nil
				}
				return detail, fallbackPollInterval, nil
			case resp.JSON401 != nil:
				return stackDetail{}, 0, fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
			case resp.JSON403 != nil:
				return stackDetail{}, 0, fmt.Errorf("forbidden: %v", resp.JSON403.Message)
			case resp.JSON404 != nil:
				return stackDetail{}, 0, fmt.Errorf("stack deleted during creation: %v", resp.JSON404.Message)
			case resp.JSON500 != nil:
				return stackDetail{}, 0, fmt.Errorf("server error: %v", resp.JSON500.Message)
			default:
				return stackDetail{}, 0, fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
			}
		}

		detail := stackDetail{stackSummary: summary}
		if detail.State != stackStateCreating {
			// Stack is not in CREATING state immediately after creation, likely already RUNNING.
			// Query stackDetail such that access details get populated (if present).
			var err error
			detail, _, err = queryStackDetail(detail.ID)
			if err != nil {
				return err
			}
		} else {
			for detail.State == stackStateCreating {
				var retryAfter time.Duration
				var err error
				detail, retryAfter, err = queryStackDetail(detail.ID)
				if err != nil {
					return err
				}
				time.Sleep(retryAfter)
			}
		}

		if s.outputFormat == outputFormatText {
			if detail.State == stackStateRunning {
				_, err := io.WriteString(s.stdout, "Stack up and running; details:\n")
				if err != nil {
					return fmt.Errorf("writing to stdout: %w", err)
				}
			} else {
				_, err := fmt.Fprintf(s.stdout, "Stack creation failed; state = %v; details:\n", detail.State)
				if err != nil {
					return fmt.Errorf("writing to stdout: %w", err)
				}
			}
			if err := writeElement(s.stdout, outputFormatText, detail); err != nil {
				return err
			}
		}

		// TODO: If we decide not to have ERROR state we should remove this.
		if detail.State != stackStateRunning {
			return commandError{
				err:       fmt.Errorf("stack (id: %v) failed to start; state = %v", detail.ID, detail.State),
				errorCode: errorCodeStackFailedToStart,
				stackID:   detail.ID,
			}
		}

		if s.outputFormat != outputFormatText {
			if err := writeElement(s.stdout, s.outputFormat, detail); err != nil {
				return err
			}
		}

		return nil
	case resp.JSON400 != nil:
		err := fmt.Errorf("bad request: %v", resp.JSON400.Message)
		if resp.JSON400.Code == "InvalidSplunkVersion" {
			return commandError{err: err, errorCode: errorCodeInvalidSplunkVersion}
		}
		return err
	case resp.JSON401 != nil:
		return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
	case resp.JSON403 != nil:
		return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
	case resp.JSON409 != nil:
		err := fmt.Errorf("conflict: %v", resp.JSON409.Message)
		if resp.JSON409.Code == "MaxStacksLimitReached" {
			return commandError{err: err, errorCode: errorCodeMaxStacksLimitReached}
		}
		return err
	case resp.JSON500 != nil:
		return fmt.Errorf("server error: %v", resp.JSON500.Message)
	default:
		return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
	}
}

func (s *sctsCLI) deleteStack(ctx context.Context, id string, wait, confirm bool) error {
	apiClient, err := s.apiClient()
	if err != nil {
		return err
	}

	if confirm {
		if s.outputFormat != outputFormatText {
			panic("unreachable")
		}

		// Before asking for confirmation, make sure the stack actually exists,
		// and print the details of the stack, to let the user know what is going
		// to be removed, before making the final decision.
		resp, err := apiClient.GetStackWithResponse(ctx, id)
		if err != nil {
			return err
		}
		switch {
		case resp.JSON200 != nil:
			// Stack exists.
		case resp.JSON401 != nil:
			return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
		case resp.JSON403 != nil:
			return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
		case resp.JSON404 != nil:
			return commandError{
				errorCode: errorCodeStackNotFound,
				err:       fmt.Errorf("not found: %v", resp.JSON404.Message),
			}
		case resp.JSON500 != nil:
			return fmt.Errorf("server error: %v", resp.JSON500.Message)
		default:
			return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
		}

		if _, err := io.WriteString(s.stdout, "You are about to delete stack:\n"); err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}

		err = writeElement(s.stdout, outputFormatText, stackSummary{
			ID:              resp.JSON200.Id,
			Name:            resp.JSON200.Name,
			SplunkVersion:   resp.JSON200.SplunkVersion,
			State:           stackState(resp.JSON200.State),
			CreatedAt:       resp.JSON200.CreatedAt,
			TerminationDate: resp.JSON200.TerminationDate,
		})
		if err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}

		if _, err := io.WriteString(s.stdout, "Confirm by typing [y|n]: "); err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}

		reader := bufio.NewReader(s.stdin)
		confirmation, err := reader.ReadString('\n')
		if err != nil {
			_, _ = io.WriteString(s.stdout, "\n")
			return fmt.Errorf("reading from stdin: %w", err)
		}

		// The prompt only shows [Y|N], but accept "yes" too since users coming
		// from other CLIs may type it out of habit.
		confirmation = strings.TrimSpace(confirmation)
		if !strings.EqualFold(confirmation, "y") && !strings.EqualFold(confirmation, "yes") {
			return fmt.Errorf("aborted the removal of stack: %v", id)
		}
	}

	resp, err := apiClient.DeleteStackWithResponse(ctx, id)
	if err != nil {
		return err
	}

	switch {
	case resp.StatusCode() == 204:
		// The stack shutdown and deletion process has started.
	case resp.JSON401 != nil:
		return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
	case resp.JSON403 != nil:
		return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
	case resp.JSON404 != nil:
		if confirm {
			// This could happen if someone leaves the terminal session running and
			// confirms the deletion after a while.
			return commandError{
				errorCode: errorCodeStackNotFound,
				err:       fmt.Errorf("stack already removed: %v", resp.JSON404.Message),
			}
		}
		return commandError{
			errorCode: errorCodeStackNotFound,
			err:       fmt.Errorf("not found: %v", resp.JSON404.Message),
		}
	case resp.JSON500 != nil:
		return fmt.Errorf("server error: %v", resp.JSON500.Message)
	default:
		return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
	}

	if !wait {
		if s.outputFormat == outputFormatText {
			if _, err = io.WriteString(s.stdout, "Stack is being stopped\n"); err != nil {
				return fmt.Errorf("writing to stdout: %w", err)
			}
		} else {
			// We have nothing important to return in json mode now, but for forwards compatibility
			// return an empty object instead of not returning anything at all, such
			// that we can introduce some fields later (if needed).
			if err := writeElement(s.stdout, s.outputFormat, struct{}{}); err != nil {
				return fmt.Errorf("writing to stdout: %w", err)
			}
		}
		return nil
	}

	if s.outputFormat == outputFormatText {
		if _, err = io.WriteString(s.stdout, "Waiting for stack to be fully stopped\n"); err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}
	}

outer:
	for {
		resp, err := apiClient.GetStackWithResponse(ctx, id)
		if err != nil {
			return err
		}
		switch {
		case resp.JSON200 != nil:
			if resp.JSON200.State == sctsapi.STOPPING {
				retryAfter := fallbackPollInterval
				if resp.Headers200 != nil && resp.Headers200.RetryAfter != nil {
					retryAfter = time.Duration(*resp.Headers200.RetryAfter) * time.Second
				}
				time.Sleep(retryAfter)
				continue
			}
		case resp.JSON401 != nil:
			return fmt.Errorf("unauthorized: %v", resp.JSON401.Message)
		case resp.JSON403 != nil:
			return fmt.Errorf("forbidden: %v", resp.JSON403.Message)
		case resp.JSON404 != nil:
			break outer
		case resp.JSON500 != nil:
			return fmt.Errorf("server error: %v", resp.JSON500.Message)
		default:
			return fmt.Errorf("unexpected response status code: %v", resp.StatusCode())
		}
	}

	if s.outputFormat == outputFormatText {
		if _, err = io.WriteString(s.stdout, "Stack successfully stopped and removed\n"); err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}
	} else {
		// We have nothing important to return in json mode now, but for forwards compatibility
		// return an empty object instead of not returning anything at all, such
		// that we can introduce some fields later (if needed).
		if err := writeElement(s.stdout, s.outputFormat, struct{}{}); err != nil {
			return fmt.Errorf("writing to stdout: %w", err)
		}
	}

	return nil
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
		return commandError{
			errorCode: errorCodeStackNotFound,
			err:       fmt.Errorf("not found: %v", resp.JSON404.Message),
		}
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
