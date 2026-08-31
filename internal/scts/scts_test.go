package scts

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/tools/txtar"
)

type noUseReader struct{ t *testing.T }

func (n noUseReader) Read(buf []byte) (int, error) {
	n.t.Errorf("noUseReader.Read was called")
	return 0, fmt.Errorf("invalid use of noUseReader")
}

type noUseTransport struct{ t *testing.T }

func (n noUseTransport) RoundTrip(*http.Request) (*http.Response, error) {
	n.t.Errorf("noUseTransport.RoundTrip was called")
	return nil, fmt.Errorf("invalid use of HTTP")
}

func noUseHTTPClient(t *testing.T) *http.Client {
	return &http.Client{Transport: noUseTransport{t}}
}

func testSetConfigDir(t *testing.T, path string) {
	prev := userConfigDir
	t.Cleanup(func() { userConfigDir = prev })
	userConfigDir = func() (string, error) { return path, nil }
}

var update = flag.Bool("update", false, "")

// invocation is a single `scts` command line from a TestCaptureOutput testdata
// file, optionally preceded by KEY=VALUE tokens that are set as environment
// variables for the duration of that invocation, e.g.:
//
//	SCTS_OUTPUT=foo scts stack list
type invocation struct {
	env  []envVar
	args []string
}

type envVar struct {
	key, value string
}

// parseInvocation splits a line into leading KEY=VALUE environment
// assignments and the remaining `scts ...` command line.
func parseInvocation(t *testing.T, line string) invocation {
	fields := strings.Fields(line)

	var env []envVar
	for len(fields) > 0 {
		key, value, ok := strings.Cut(fields[0], "=")
		if !ok {
			break
		}
		env = append(env, envVar{key: key, value: value})
		fields = fields[1:]
	}

	if len(fields) == 0 || fields[0] != "scts" {
		t.Fatalf("invalid instruction %q", line)
	}

	return invocation{env: env, args: fields}
}

func (inv invocation) String() string {
	var b strings.Builder
	for _, e := range inv.env {
		fmt.Fprintf(&b, "%s=%s ", e.key, e.value)
	}
	b.WriteString(strings.Join(inv.args, " "))
	return b.String()
}

func runInvocation(t *testing.T, inv invocation) (stdout, stderr bytes.Buffer, exitCode int) {
	for _, e := range inv.env {
		t.Setenv(e.key, e.value)
	}
	exitCode = Run(t.Context(), "test-version", inv.args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	return stdout, stderr, exitCode
}

// TestCaptureOutput runs all test cases stored as files in ./testdata/TestCaptureOutput.
//
// Such files are txtar files containing the scts commands to execute and the expected
// stdout, stderr and exit code. When multiple scts commands are present in the testfile,
// the test assert that all of the command executions results are the same. Each command
// line may be preceded by KEY=VALUE tokens to set environment variables for that
// invocation only, e.g. `SCTS_OUTPUT=foo scts stack list`.
//
// Use this test for all cases, that do not require any other additional setup like
// network calls, file IO, mainly CLI parsing, argument validations.
//
// To add a new testcase, create a new file in ./testdata/TestCaptureOutput/<file>,
// including a scts command to execute, next run this test with -update,
// observe the snapshot file changing.
//
// Run with -update to regenerate these files.
func TestCaptureOutput(t *testing.T) {
	testSetConfigDir(t, "/home/user/.config")

	testdir := filepath.Join("testdata", t.Name())
	files, err := os.ReadDir(testdir)
	if err != nil {
		t.Fatal(err)
	}

	for _, file := range files {
		t.Run(file.Name(), func(t *testing.T) {
			path := filepath.Join(testdir, file.Name())
			ar, err := txtar.ParseFile(path)
			if err != nil {
				t.Fatal(err)
			}

			var invocations []invocation

			for line := range strings.Lines(string(ar.Comment)) {
				line = strings.TrimRight(line, "\n")
				if len(strings.Fields(line)) == 0 {
					continue
				}
				invocations = append(invocations, parseInvocation(t, line))
			}

			if len(invocations) == 0 {
				t.Fatal("no invocations found in testdata file")
			}

			if *update {
				var (
					firstStdout, firstStderr string
					firstExitCode            = 0
				)

				for i, inv := range invocations {
					stdout, stderr, gotExitCode := runInvocation(t, inv)

					if i == 0 {
						firstStdout = stdout.String()
						firstStderr = stderr.String()
						firstExitCode = gotExitCode
					} else {
						if gotExitCode != firstExitCode {
							t.Errorf("%v: exit code = %v; want %v; as in %v", inv, gotExitCode, firstExitCode, invocations[0])
						}
						if diff := cmp.Diff(firstStdout, stdout.String()); diff != "" {
							t.Errorf("%v: stdout mismatch than in %v (-want +got):\n%s", inv, invocations[0], diff)
						}
						if diff := cmp.Diff(firstStderr, stderr.String()); diff != "" {
							t.Errorf("%v: stderr mismatch than in %v (-want +got):\n%s", inv, invocations[0], diff)
						}
					}
				}

				newAr := &txtar.Archive{
					Comment: ar.Comment,
					Files: []txtar.File{
						{Name: "stdout", Data: []byte(firstStdout)},
						{Name: "stderr", Data: []byte(firstStderr)},
						{Name: "exit-code", Data: []byte(fmt.Sprintf("%v", firstExitCode))},
					},
				}
				if err := os.WriteFile(path, txtar.Format(newAr), 0o644); err != nil {
					t.Fatal(err)
				}

				return
			}

			for _, inv := range invocations {
				stdout, stderr, gotExitCode := runInvocation(t, inv)

				txtarFile := func(name string) string {
					for _, f := range ar.Files {
						if f.Name == name {
							return string(f.Data)
						}
					}
					return ""
				}

				wantStdout := txtarFile("stdout")
				wantStderr := txtarFile("stderr")
				wantExitCode := txtarFile("exit-code")

				if fmt.Sprintf("%v\n", gotExitCode) != wantExitCode {
					t.Errorf("%v: exit code = %v; want %v", inv, gotExitCode, wantExitCode)
				}
				if diff := cmp.Diff(wantStdout, stdout.String()); diff != "" {
					t.Errorf("%v: stdout mismatch (-want +got):\n%s", inv, diff)
				}
				if diff := cmp.Diff(wantStderr, stderr.String()); diff != "" {
					t.Errorf("%v: stderr mismatch (-want +got):\n%s", inv, diff)
				}
			}
		})
	}
}

func TestMissingArgs(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "", []string{}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if stdout.String() != "" {
		t.Errorf(`stdout.String() = %q; want = ""`, stdout.String())
	}
	wantStdErr := "missing args\n"
	if stderr.String() != wantStdErr {
		t.Errorf("stdout.String() = %q; want = %q", stderr.String(), wantStdErr)
	}
}

// writeConfigFile writes contents to <configDir>/scts/scts.json, where configDir
// backs userConfigDir for the duration of the test, and returns the config file path.
func writeConfigFile(t *testing.T, contents string) string {
	t.Helper()

	root := t.TempDir()
	testSetConfigDir(t, root)

	path, err := userConfigFile()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// missingPathPlaceholder in a test case's args/env is replaced with the path
// to a config file that does not exist, freshly generated per test case.
const missingPathPlaceholder = "$MISSING_CONFIG_PATH"

// stackListArgs invokes an authenticated command, used by test cases that
// don't care which authenticated command runs.
var stackListArgs = []string{"scts", "stack", "list"}

// TestConfigAndAuthLoading covers config/auth loading and precedence
// behavior end-to-end via Run(). configFile, if non-empty, is written at the
// default config path before the invocation; noConfigFile skips even that
// default path's directory, simulating no config file existing anywhere.
func TestConfigAndAuthLoading(t *testing.T) {
	const secret = "super-secret-token-value"

	tests := []struct {
		name               string
		configFile         string
		noConfigFile       bool
		env                []envVar
		args               []string
		wantCode           int
		wantStderrContains string
		wantSecret         string
	}{
		{
			name:               "missing token fails authenticated command",
			configFile:         `{}`,
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "no access token configured",
		},
		{
			name:       "login does not require token",
			configFile: `{}`,
			args:       []string{"scts", "login"},
			wantCode:   0,
		},
		{
			name:       "token env overrides config file",
			configFile: `{"auth":{"token":"file-token"}}`,
			env:        []envVar{{key: "SCTS_TOKEN", value: "env-token"}},
			args:       stackListArgs,
			wantCode:   0,
		},
		{
			name:       "token from config file",
			configFile: `{"auth":{"token":"file-token"}}`,
			args:       stackListArgs,
			wantCode:   0,
		},
		{
			name:         "missing config file at default path is not an error",
			noConfigFile: true,
			env:          []envVar{{key: "SCTS_TOKEN", value: "some-token"}},
			args:         stackListArgs,
			wantCode:     0,
		},
		{
			name:               "missing config file at explicit flag path fails run",
			noConfigFile:       true,
			args:               []string{"scts", "--config", missingPathPlaceholder, "stack", "list"},
			wantCode:           1,
			wantStderrContains: "config file not found",
		},
		{
			name:               "missing config file at explicit env path fails run",
			noConfigFile:       true,
			env:                []envVar{{key: "SCTS_CONFIG", value: missingPathPlaceholder}},
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "config file not found",
		},
		{
			name:               "malformed config file fails run",
			configFile:         `{not valid json`,
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "parsing config file",
		},
		{
			name:               "negative timeout in config file fails run",
			configFile:         `{"timeout":-5}`,
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "invalid timeout in config file",
		},
		{
			name:               "timeout above max in config file fails run",
			configFile:         `{"timeout":3601}`,
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "invalid timeout in config file",
		},
		{
			name:       "token value never printed",
			configFile: fmt.Sprintf(`{"auth":{"token":%q}}`, secret),
			// Trigger an unrelated failure (invalid output format) after
			// config/auth loading, to ensure the token never leaks into any
			// output path.
			args:       []string{"scts", "--output", "foobar", "stack", "list"},
			wantCode:   1,
			wantSecret: secret,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			switch {
			case tt.noConfigFile:
				testSetConfigDir(t, filepath.Join(t.TempDir(), "does-not-exist"))
			case tt.configFile != "":
				writeConfigFile(t, tt.configFile)
			}

			missingPath := filepath.Join(t.TempDir(), "does-not-exist.json")
			args := make([]string, len(tt.args))
			for i, a := range tt.args {
				if a == missingPathPlaceholder {
					a = missingPath
				}
				args[i] = a
			}
			for _, e := range tt.env {
				if e.value == missingPathPlaceholder {
					e.value = missingPath
				}
				t.Setenv(e.key, e.value)
			}

			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
			if code != tt.wantCode {
				t.Errorf("Run() = %v; want = %v; stderr = %q", code, tt.wantCode, stderr.String())
			}
			if tt.wantStderrContains != "" && !strings.Contains(stderr.String(), tt.wantStderrContains) {
				t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), tt.wantStderrContains)
			}
			if tt.wantSecret != "" && (strings.Contains(stdout.String(), tt.wantSecret) || strings.Contains(stderr.String(), tt.wantSecret)) {
				t.Errorf("output leaked secret value: stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

func TestLocalizingDefaultConfigPathError(t *testing.T) {
	prev := userConfigDir
	t.Cleanup(func() { userConfigDir = prev })
	userConfigDir = func() (string, error) { return "", errors.New("error looking up user config dir") }

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "", []string{"scts"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if stdout.String() != "" {
		t.Errorf(`stdout.String() = %q; want = ""`, stdout.String())
	}
	wantStdErr := "failed localizing default config path: determining user configuration dir: error looking up user config dir\n"
	if stderr.String() != wantStdErr {
		t.Errorf("stdout.String() = %q; want = %q", stderr.String(), wantStdErr)
	}
}
