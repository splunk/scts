package scts

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"golang.org/x/tools/txtar"

	"github.com/splunk/scts/internal/sctsapi"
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

func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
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

	// Unset all "SCTS_*" environment variables.
	for _, env := range os.Environ() {
		key, _, ok := strings.Cut(env, "=")
		if ok && strings.HasPrefix(key, "SCTS_") {
			unsetEnv(t, key)
		}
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

// TestConfigAndAuthLoading covers config/auth loading and precedence
// behavior end-to-end via Run(). configFile, if non-empty, is written at the
// default config path before the invocation; noConfigFile skips even that
// default path's directory, simulating no config file existing anywhere.
func TestConfigAndAuthLoading(t *testing.T) {
	const secret = "super-secret-token-value"

	// stackListArgs invokes an authenticated command, used by test cases
	// that don't care which authenticated command runs.
	stackListArgs := []string{"scts", "stack", "list"}

	missingPath := filepath.Join(t.TempDir(), "does-not-exist.json")

	tests := []struct {
		name               string
		configFile         string
		noConfigFile       bool
		env                []envVar
		args               []string
		wantCode           int
		wantStderrContains string
		outputNotContains  string
		// wantToken, if non-empty, indicates that the invocation is expected
		// to reach the SCTS API: a mock API server is started, its URL
		// injected via SCTS_API_URL, and the request's Authorization header
		// is asserted to carry this token. This also confirms which of
		// several possible token sources actually won.
		wantToken string
	}{
		{
			name:               "missing token fails authenticated command",
			configFile:         `{}`,
			args:               stackListArgs,
			wantCode:           1,
			wantStderrContains: "no access token configured",
		},
		{
			name:       "token env overrides config file",
			configFile: `{"auth":{"token":"file-token"}}`,
			env:        []envVar{{key: "SCTS_TOKEN", value: "env-token"}},
			args:       stackListArgs,
			wantCode:   0,
			wantToken:  "env-token",
		},
		{
			name:       "token from config file",
			configFile: `{"auth":{"token":"file-token"}}`,
			args:       stackListArgs,
			wantCode:   0,
			wantToken:  "file-token",
		},
		{
			name:         "missing config file at default path is not an error",
			noConfigFile: true,
			env:          []envVar{{key: "SCTS_TOKEN", value: "some-token"}},
			args:         stackListArgs,
			wantCode:     0,
			wantToken:    "some-token",
		},
		{
			name:               "missing config file at explicit flag path fails run",
			noConfigFile:       true,
			args:               []string{"scts", "--config", missingPath, "stack", "list"},
			wantCode:           1,
			wantStderrContains: "config file not found",
		},
		{
			name:               "missing config file at explicit env path fails run",
			noConfigFile:       true,
			env:                []envVar{{key: "SCTS_CONFIG", value: missingPath}},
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
			args:              []string{"scts", "--output", "foobar", "stack", "list"},
			wantCode:          1,
			outputNotContains: secret,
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

			// Isolate from any SCTS_TOKEN set in the developer's shell; test
			// cases that want a token set it explicitly via tt.env below.
			unsetEnv(t, "SCTS_TOKEN")

			for _, e := range tt.env {
				t.Setenv(e.key, e.value)
			}

			httpClient := noUseHTTPClient(t)
			if tt.wantToken != "" {
				apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if got := r.Header.Get("Authorization"); got != "Bearer "+tt.wantToken {
						t.Errorf("Authorization header = %q; want %q", got, "Bearer "+tt.wantToken)
					}
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusOK)
					if err := json.MarshalWrite(w, sctsapi.StackListResponse{}); err != nil {
						t.Fatal(err)
					}
				}))
				t.Cleanup(apiServer.Close)
				t.Setenv("SCTS_API_URL", apiServer.URL)
				httpClient = apiServer.Client()
			}

			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), "test-version", tt.args, noUseReader{t}, &stdout, &stderr, httpClient)
			if code != tt.wantCode {
				t.Errorf("Run() = %v; want = %v; stderr = %q", code, tt.wantCode, stderr.String())
			}
			if tt.wantStderrContains != "" && !strings.Contains(stderr.String(), tt.wantStderrContains) {
				t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), tt.wantStderrContains)
			}
			if tt.outputNotContains != "" && (strings.Contains(stdout.String(), tt.outputNotContains) || strings.Contains(stderr.String(), tt.outputNotContains)) {
				t.Errorf("output leaked secret value: stdout = %q, stderr = %q", stdout.String(), stderr.String())
			}
		})
	}
}

func TestUserAgentHeader(t *testing.T) {
	runtimeVersion := strings.TrimPrefix(runtime.Version(), "go")

	tests := []struct {
		name          string
		wantUserAgent string
		version       string
	}{
		{
			name:          "valid version",
			wantUserAgent: fmt.Sprintf("scts-cli/v1.2.3 go/%s", runtimeVersion),
			version:       "v1.2.3",
		},
		{
			name:          "devel version",
			wantUserAgent: fmt.Sprintf("scts-cli/devel go/%s", runtimeVersion),
			version:       "(devel)",
		},
		{
			name:          "unknown version",
			wantUserAgent: fmt.Sprintf("scts-cli/unknown go/%s", runtimeVersion),
			version:       "(unknown)",
		},
		{
			name:          "commit version",
			wantUserAgent: fmt.Sprintf("scts-cli/v0.0.0-20261109120000-abcdef123456 go/%s", runtimeVersion),
			version:       "v0.0.0-20261109120000-abcdef123456",
		},
	}

	args := []string{"scts", "--output", "json", "stack", "list"}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			apiServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("User-Agent"); got != tc.wantUserAgent {
					t.Errorf("User-Agent header = %q; want %q", got, tc.wantUserAgent)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				if err := json.MarshalWrite(w, sctsapi.StackListResponse{}); err != nil {
					t.Fatal(err)
				}
			}))
			t.Cleanup(apiServer.Close)
			t.Setenv("SCTS_API_URL", apiServer.URL)
			t.Setenv("SCTS_TOKEN", "test-token")
			testSetConfigDir(t, t.TempDir())
			httpClient := apiServer.Client()

			var stdout, stderr bytes.Buffer
			code := Run(t.Context(), tc.version, args, noUseReader{t}, &stdout, &stderr, httpClient)
			if code != 0 {
				t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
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

func TestLogin(t *testing.T) {
	const loginPreamble = `To authenticate, create an access token here:

https://dev.splunk.com/developer-program/keys/

Then paste it below.

Token: `

	dirIsEmpty := func(dir string) func(t *testing.T) {
		return func(t *testing.T) {
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(files) != 0 {
				t.Errorf("%v is not empty", dir)
			}
		}
	}

	fileContent := func(path, want string) func(t *testing.T) {
		return func(t *testing.T) {
			contents, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(want, string(contents)); diff != "" {
				t.Errorf("file contents at %v mismatch (-want +got):\n%s", path, diff)
			}
		}
	}

	mkdir := func(path string) func(t *testing.T) {
		return func(t *testing.T) {
			if err := os.MkdirAll(path, 0777); err != nil {
				t.Fatal(err)
			}
		}
	}

	writeFile := func(path, contents string, perm os.FileMode) func(t *testing.T) {
		return func(t *testing.T) {
			if err := os.WriteFile(path, []byte(contents), perm); err != nil {
				t.Fatal(err)
			}
		}
	}

	checkPerm := func(path string, wantPerm fs.FileMode) func(t *testing.T) {
		return func(t *testing.T) {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			perm := info.Mode().Perm()
			if perm != wantPerm {
				t.Errorf("%v got perm = %v; want = %v", path, perm, wantPerm)
			}
		}
	}

	temp := t.TempDir()
	configDir := filepath.Join(temp, ".config")
	dir := filepath.Join(temp, "dir")

	cases := []struct {
		name string

		args      []string
		env       [][2]string
		prepare   []func(t *testing.T)
		configDir string // $HOME/.config

		wantExitCode       int
		terminalOperations []operation
		check              []func(t *testing.T)
	}{
		{
			// $HOME/.config/scts directory exists.
			name:      "configDir/scts exists",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(*testing.T){
				mkdir(filepath.Join(configDir, "scts")),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				checkPerm(filepath.Join(configDir, "scts", "scts.json"), 0600),
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			// $HOME/.config directory exists.
			// $HOME/.config/scts directory does not exist (will be created implicitly).
			name:      "configDir/scts does not exist",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				checkPerm(filepath.Join(configDir, "scts", "scts.json"), 0600),
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			// $HOME/.config directory does not exist.
			// $HOME/.config, $HOME/.config/scts directories will be created.
			name:      "configDir does not exist",
			configDir: filepath.Join(dir, ".config"),
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(dir, ".config", "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				checkPerm(filepath.Join(dir, ".config", "scts", "scts.json"), 0600),
				fileContent(filepath.Join(dir, ".config", "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			name:      "default config is an empty file",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), "", 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			name:      "default config contains an invalid JSON object",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), "<", 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{
					typ:  opTypeStderr,
					data: fmt.Sprintf("parsing JSON config file %v: jsontext: invalid character '<' at start of value\n", filepath.Join(configDir, "scts", "scts.json")),
				},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `<`),
			},
		},
		{
			name:      "default config contains empty JSON object",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), "{}", 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			name:      "default config contains token",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), `{"auth": {"token": "my-previous-token"}}`, 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},
		{
			name:      "default config contains token and timeout",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), `{"auth": {"token": "my-previous-token"}, "timeout": 20}`, 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    },
    "timeout": 20
}
`),
			},
		},
		{
			name:      "default config contains unknown field",
			configDir: configDir,
			args:      []string{"scts", "login"},
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), `{"auth": {"token": "my-previous-token"}, "unknown": 20}`, 0777),
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},

		{
			// dir/config does not exist and should not be created implicitly.
			name:      "config flag to a file that resides in an unexisting directory",
			configDir: configDir,
			args:      []string{"scts", "login", "-config", filepath.Join(dir, "config", "scts.json")},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{
					typ:  opTypeStderr,
					data: fmt.Sprintf("reading config file: open %v: no such file or directory\n", filepath.Join(dir, "config", "scts.json")),
				},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
				dirIsEmpty(dir),
			},
		},
		{
			name:      "config flag to a file that does not exist",
			configDir: configDir,
			prepare:   []func(t *testing.T){mkdir(filepath.Join(dir, "config"))},
			args:      []string{"scts", "login", "-config", filepath.Join(dir, "config", "scts.json")},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(dir, "config", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
				checkPerm(filepath.Join(dir, "config", "scts.json"), 0600),
				fileContent(filepath.Join(dir, "config", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},

		{
			name:      "SCTS_CONFIG to a file that resides in an unexisting directory",
			configDir: configDir,
			args:      []string{"scts", "login"},
			env: [][2]string{
				{"SCTS_CONFIG", filepath.Join(dir, "config", "scts.json")},
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{
					typ:  opTypeStderr,
					data: fmt.Sprintf("reading config file: open %v: no such file or directory\n", filepath.Join(dir, "config", "scts.json")),
				},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
				dirIsEmpty(dir),
			},
		},
		{
			name:      "SCTS_CONFIG to a file that does not exist",
			configDir: configDir,
			prepare:   []func(t *testing.T){mkdir(filepath.Join(dir, "config"))},
			args:      []string{"scts", "login"},
			env: [][2]string{
				{"SCTS_CONFIG", filepath.Join(dir, "config", "scts.json")},
			},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(dir, "config", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
				checkPerm(filepath.Join(dir, "config", "scts.json"), 0600),
				fileContent(filepath.Join(dir, "config", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},

		{
			name:      "configDir dir untouched when config flag used",
			configDir: configDir,
			prepare: []func(t *testing.T){
				mkdir(filepath.Join(dir, "config")),
				mkdir(filepath.Join(configDir, "scts")),
				writeFile(filepath.Join(configDir, "scts", "scts.json"), `invalid file contents`, 0777),
			},
			args: []string{"scts", "login", "-config", filepath.Join(dir, "config", "scts.json")},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "my-token\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(dir, "config", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `invalid file contents`),
				fileContent(filepath.Join(dir, "config", "scts.json"), `{
    "auth": {
        "token": "my-token"
    }
}
`),
			},
		},

		{
			// e.g triggered by CTRL-D.
			name:      "stdin closed before any input",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, err: io.EOF},
				{typ: opTypeStdout, data: "\n"},
				{typ: opTypeStderr, data: "reading from stdin: EOF\n"},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
			},
		},
		{
			// e.g triggered by CTRL-D.
			name:      "stdin closed after partial input",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "somedata", err: io.EOF},
				{typ: opTypeStdout, data: "\n"},
				{typ: opTypeStderr, data: "reading from stdin: EOF\n"},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
			},
		},

		{
			name:      "empty token",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: "\n"},
				{typ: opTypeStderr, data: "empty token, aborting\n"},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
			},
		},
		{
			name:      "whitespace",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: " \t\r\n"},
				{typ: opTypeStderr, data: "empty token, aborting\n"},
			},
			wantExitCode: 1,
			check: []func(t *testing.T){
				dirIsEmpty(configDir),
			},
		},
		{
			name:      "token whitespace",
			configDir: configDir,
			args:      []string{"scts", "login"},
			terminalOperations: []operation{
				{typ: opTypeStdout, data: loginPreamble},
				{typ: opTypeStdin, data: " \t\rtoken \t\r\n"},
				{typ: opTypeStdout, data: fmt.Sprintf("Successfully stored at: %v\n", filepath.Join(configDir, "scts", "scts.json"))},
			},
			wantExitCode: 0,
			check: []func(t *testing.T){
				fileContent(filepath.Join(configDir, "scts", "scts.json"), `{
    "auth": {
        "token": "token"
    }
}
`),
			},
		},
	}

	for _, tt := range cases {
		if err := os.RemoveAll(configDir); err != nil {
			t.Fatal(err)
		}
		if err := os.RemoveAll(dir); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(configDir, 0777); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(dir, 0777); err != nil {
			t.Fatal(err)
		}

		t.Run(tt.name, func(t *testing.T) {
			testSetConfigDir(t, tt.configDir)
			for _, v := range tt.env {
				t.Setenv(v[0], v[1])
			}
			for _, prepare := range tt.prepare {
				prepare(t)
			}

			stdin, stdout, stderr, _, end := testTerminal(t, tt.terminalOperations)
			exitCode := Run(t.Context(), "test-version", tt.args, stdin, stdout, stderr, noUseHTTPClient(t))
			end()
			if exitCode != tt.wantExitCode {
				t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
			}

			for _, check := range tt.check {
				check(t)
			}
		})
	}
}
