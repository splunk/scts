package scts

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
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

// TestCaptureOutput runs all test cases stored as files in ./testdata/TestCaptureOutput.
//
// Such files are txtar files containing the scts commands to execute and the expected
// stdout, stderr and exit code. When multiple scts commands are present in the testfile,
// the test assert that all of the command executions results are the same.
//
// Use this test for all cases, that do not require any other additional setup like
// network calls, file IO, mainly CLI parsing, argument validations.
//
// To add a new testcase, create a new file in ./testdata/TestCaptureOutput/<file>,
// including a scts command to execute, next run this test with -update,
// obvserve the snapshot file changing.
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

			var invocations [][]string

			for line := range strings.Lines(string(ar.Comment)) {
				line = strings.TrimRight(line, "\n")
				exploded := strings.Fields(line)
				if len(exploded) == 0 {
					continue
				}
				switch exploded[0] {
				case "scts":
					invocations = append(invocations, exploded)
				default:
					t.Fatalf("invalid instruction %q", exploded[0])
				}
			}

			if len(invocations) == 0 {
				t.Fatal("no invocations found in testdata file")
			}

			if *update {
				var (
					firstStdout, firstStderr string
					firstExitCode            = 0
				)

				for i, args := range invocations {
					var stdout, stderr bytes.Buffer
					gotExitCode := Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))

					if i == 0 {
						firstStdout = stdout.String()
						firstStderr = stderr.String()
						firstExitCode = gotExitCode
					} else {
						if gotExitCode != firstExitCode {
							t.Errorf("%v: exit code = %v; want %v; as in %v", strings.Join(args, " "), gotExitCode, firstExitCode, strings.Join(invocations[0], " "))
						}
						if diff := cmp.Diff(firstStdout, stdout.String()); diff != "" {
							t.Errorf("%v: stdout mismatch than in %v (-want +got):\n%s", strings.Join(args, " "), strings.Join(invocations[0], " "), diff)
						}
						if diff := cmp.Diff(firstStderr, stderr.String()); diff != "" {
							t.Errorf("%v: stderr mismatch than in %v (-want +got):\n%s", strings.Join(args, " "), strings.Join(invocations[0], " "), diff)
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

			for _, args := range invocations {
				var stdout, stderr bytes.Buffer
				gotExitCode := Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))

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
					t.Errorf("%v: exit code = %v; want %v", strings.Join(args, " "), gotExitCode, wantExitCode)
				}
				if diff := cmp.Diff(wantStdout, stdout.String()); diff != "" {
					t.Errorf("%v: stdout mismatch (-want +got):\n%s", strings.Join(args, " "), diff)
				}
				if diff := cmp.Diff(wantStderr, stderr.String()); diff != "" {
					t.Errorf("%v: stderr mismatch (-want +got):\n%s", strings.Join(args, " "), diff)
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

func TestMissingTokenFailsAuthenticatedCommand(t *testing.T) {
	writeConfigFile(t, `{}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "no access token configured") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "no access token configured")
	}
}

func TestLoginDoesNotRequireToken(t *testing.T) {
	writeConfigFile(t, `{}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "login"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
}

func TestTokenEnvOverridesConfigFile(t *testing.T) {
	writeConfigFile(t, `{"auth":{"token":"file-token"}}`)
	t.Setenv("SCTS_TOKEN", "env-token")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
}

func TestTokenFromConfigFile(t *testing.T) {
	writeConfigFile(t, `{"auth":{"token":"file-token"}}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
}

func TestMissingConfigFileAtDefaultPathIsNotAnError(t *testing.T) {
	testSetConfigDir(t, filepath.Join(t.TempDir(), "does-not-exist"))
	t.Setenv("SCTS_TOKEN", "some-token")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
}

func TestMissingConfigFileAtExplicitFlagPathFailsRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.json")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--config", path, "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "config file not found") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "config file not found")
	}
}

func TestMissingConfigFileAtExplicitEnvPathFailsRun(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.json")
	t.Setenv("SCTS_CONFIG", path)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "config file not found") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "config file not found")
	}
}

func TestMalformedConfigFileFailsRun(t *testing.T) {
	writeConfigFile(t, `{not valid json`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "parsing config file") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "parsing config file")
	}
}

func TestNegativeTimeoutFlagFailsRun(t *testing.T) {
	writeConfigFile(t, `{}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--timeout", "-1", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "invalid timeout") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "invalid timeout")
	}
}

func TestNegativeTimeoutInConfigFileFailsRun(t *testing.T) {
	writeConfigFile(t, `{"timeout":-5}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "invalid timeout in config file") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "invalid timeout in config file")
	}
}

func TestTimeoutAboveMaxFlagFailsRun(t *testing.T) {
	writeConfigFile(t, `{}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--timeout", "3601", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "invalid timeout") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "invalid timeout")
	}
}

func TestTimeoutAboveMaxInConfigFileFailsRun(t *testing.T) {
	writeConfigFile(t, `{"timeout":3601}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "invalid timeout in config file") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "invalid timeout in config file")
	}
}

func TestConfigFileLoosePermissionsWarnsButStillLoads(t *testing.T) {
	path := writeConfigFile(t, `{"auth":{"token":"a-token"}}`)
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "readable or writable by others") {
		t.Errorf("stderr.String() = %q; want a loose-permissions warning", stderr.String())
	}
}

func TestTokenValueNeverPrinted(t *testing.T) {
	const secret = "super-secret-token-value"
	writeConfigFile(t, fmt.Sprintf(`{"auth":{"token":%q}}`, secret))

	// Trigger an unrelated failure (invalid output format) after config/auth loading,
	// to ensure the token never leaks into any output path.
	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--output", "foobar", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Errorf("output leaked token value: stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func TestDebugPrintsEffectiveConfigToStderr(t *testing.T) {
	writeConfigFile(t, `{"timeout":30}`)
	t.Setenv("SCTS_TOKEN", "some-token")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--debug", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if stdout.String() != "" {
		t.Errorf("stdout.String() = %q; want empty, debug output must go to stderr", stdout.String())
	}
	if !strings.Contains(stderr.String(), "timeout") || !strings.Contains(stderr.String(), "30") {
		t.Errorf("stderr.String() = %q; want to contain resolved timeout", stderr.String())
	}
}

func TestDebugNeverPrintsTokenValue(t *testing.T) {
	const secret = "super-secret-token-value"
	writeConfigFile(t, `{}`)
	t.Setenv("SCTS_TOKEN", secret)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--debug", "stack", "list"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if strings.Contains(stdout.String(), secret) || strings.Contains(stderr.String(), secret) {
		t.Errorf("--debug output leaked token value: stdout = %q, stderr = %q", stdout.String(), stderr.String())
	}
}

func TestDebugRespectsNoColor(t *testing.T) {
	writeConfigFile(t, `{}`)
	t.Setenv("NO_COLOR", "1")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--debug", "login"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "\x1b[") {
		t.Errorf("stderr.String() = %q; want no ANSI escape codes when NO_COLOR is set", stderr.String())
	}
}

func TestDebugOmitsAPIURLWhenUnset(t *testing.T) {
	writeConfigFile(t, `{}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--debug", "login"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if strings.Contains(stderr.String(), "api-url") {
		t.Errorf("stderr.String() = %q; want no api-url entry when SCTS_API_URL is unset", stderr.String())
	}
}

func TestDebugShowsAPIURLWhenSet(t *testing.T) {
	writeConfigFile(t, `{}`)
	t.Setenv("SCTS_API_URL", "https://internal.example.com")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--debug", "login"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "api-url") {
		t.Errorf("stderr.String() = %q; want an api-url entry when SCTS_API_URL is set", stderr.String())
	}
	if strings.Contains(stderr.String(), "internal.example.com") {
		t.Errorf("stderr.String() = %q; want api-url value redacted, not the actual URL", stderr.String())
	}
}

func TestConfigInitCreatesFileAtDefaultPath(t *testing.T) {
	root := t.TempDir()
	testSetConfigDir(t, root)

	wantPath, err := userConfigFile()
	if err != nil {
		t.Fatal(err)
	}

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "config", "init"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), wantPath) {
		t.Errorf("stdout.String() = %q; want to contain %q", stdout.String(), wantPath)
	}

	cfg, err := loadFileConfig(wantPath, true, io.Discard)
	if err != nil {
		t.Fatalf("loadFileConfig() on created file: %v", err)
	}
	if cfg != (fileConfig{}) {
		t.Errorf("loadFileConfig() on created file = %+v; want zero value", cfg)
	}

	data, err := os.ReadFile(wantPath)
	if err != nil {
		t.Fatalf("reading created config file: %v", err)
	}
	for _, field := range []string{"auth", "token", "timeout"} {
		if !strings.Contains(string(data), field) {
			t.Errorf("created config file = %q; want it to list field %q", data, field)
		}
	}
}

func TestConfigInitFailsIfFileAlreadyExists(t *testing.T) {
	writeConfigFile(t, `{"auth":{"token":"existing-token"}}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "config", "init"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 1 {
		t.Errorf("Run() = %v; want = 1", code)
	}
	if !strings.Contains(stderr.String(), "already exists") {
		t.Errorf("stderr.String() = %q; want to contain %q", stderr.String(), "already exists")
	}
}

func TestConfigInitForceOverwritesExistingFile(t *testing.T) {
	path := writeConfigFile(t, `{"auth":{"token":"existing-token"}}`)

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "config", "init", "--force"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading overwritten config file: %v", err)
	}
	if strings.Contains(string(data), "existing-token") {
		t.Errorf("config file was not overwritten: %q", data)
	}
}

func TestConfigInitWithExplicitMissingConfigPathSucceeds(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "scts.json")

	var stdout, stderr bytes.Buffer
	code := Run(t.Context(), "test-version", []string{"scts", "--config", path, "config", "init"}, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))
	if code != 0 {
		t.Errorf("Run() = %v; want = 0; stderr = %q", code, stderr.String())
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("expected config file to be created at %s: %v", path, err)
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
