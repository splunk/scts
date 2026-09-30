package scts

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/splunk/scts/internal/sctsapi"
	"github.com/splunk/scts/internal/textoutput"
)

// newTestServer starts an httptest.Server that asserts the incoming request's
// method, path and Authorization header, then responds with status and, if
// body is non-nil, body JSON-encoded.
func newTestServer(t *testing.T, wantMethod, wantPath string, status int, body any) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != wantMethod {
			t.Errorf("request method = %v; want %v", r.Method, wantMethod)
		}
		if r.URL.Path != wantPath {
			t.Errorf("request path = %v; want %v", r.URL.Path, wantPath)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization header = %q; want %q", got, "Bearer test-token")
		}

		if body != nil {
			w.Header().Set("Content-Type", "application/json")
		}
		w.WriteHeader(status)
		if body != nil {
			if err := json.MarshalWrite(w, body); err != nil {
				t.Fatal(err)
			}
		}
	}))
	t.Cleanup(server.Close)

	return server
}

// mustMarshalSlice renders vals the same way writeSlice's text format does,
// for use as a literal wantOutput value in table-driven tests.
func mustMarshalSlice[T any](t *testing.T, vals []T) string {
	t.Helper()

	var buf bytes.Buffer
	if err := textoutput.MarshalSlice(&buf, vals); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// mustMarshalElement renders val the same way writeElement's text format
// does, for use as a literal wantOutput value in table-driven tests.
func mustMarshalElement[T any](t *testing.T, val T) string {
	t.Helper()

	var buf bytes.Buffer
	if err := textoutput.MarshalElement(&buf, val); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// mustMarshalSliceJSON renders vals the same way writeSlice's json format
// does, for use as a literal wantOutput value in table-driven tests.
func mustMarshalSliceJSON[S ~[]T, T any](t *testing.T, vals S) string {
	t.Helper()

	var buf bytes.Buffer
	if err := writeSlice(&buf, outputFormatJSON, vals); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

// mustMarshalElementJSON renders val the same way writeElement's json format
// does, for use as a literal wantOutput value in table-driven tests.
func mustMarshalElementJSON[T any](t *testing.T, val T) string {
	t.Helper()

	var buf bytes.Buffer
	if err := writeElement(&buf, outputFormatJSON, val); err != nil {
		t.Fatal(err)
	}
	return buf.String()
}

func TestGetVersions(t *testing.T) {
	versions := []sctsapi.SplunkVersion{
		{BuildVersion: "10.4", ReleaseName: "Twix", Status: sctsapi.Released},
		{BuildVersion: "10.5+beta", ReleaseName: "Uno", Status: sctsapi.Unreleased},
	}

	tests := []struct {
		name         string
		status       int
		body         any
		outputFormat outputFormat
		wantStderr   string
		wantStdout   string
	}{
		{
			name:         "success text",
			status:       200,
			body:         sctsapi.StackVersionsResponse{Versions: versions},
			outputFormat: outputFormatText,
			wantStdout: `BuildVersion ReleaseName Status
10.4         Twix        released
10.5+beta    Uno         unreleased
`,
		},
		{
			name:         "success json",
			status:       200,
			body:         sctsapi.StackVersionsResponse{Versions: versions},
			outputFormat: outputFormatJSON,
			wantStdout: `{
    "versions": [
        {
            "buildVersion": "10.4",
            "releaseName": "Twix",
            "status": "released"
        },
        {
            "buildVersion": "10.5+beta",
            "releaseName": "Uno",
            "status": "unreleased"
        }
    ]
}
`,
		},
		{
			name:       "401",
			status:     401,
			body:       sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantStderr: "unauthorized: invalid bearer token\n",
		},
		{
			name:       "403",
			status:     403,
			body:       sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantStderr: "forbidden: user not whitelisted\n",
		},
		{
			name:       "500",
			status:     500,
			body:       sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantStderr: "server error: internal error\n",
		},
		{
			name:       "unexpected status",
			status:     418,
			wantStderr: "unexpected response status code: 418\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testSetConfigDir(t, t.TempDir())
			unsetEnv(t, "SCTS_TOKEN")
			t.Setenv("SCTS_TOKEN", "test-token")

			server := newTestServer(t, http.MethodGet, "/v1/stacks/versions", tt.status, tt.body)
			t.Setenv("SCTS_API_URL", server.URL)

			var stdout bytes.Buffer
			var stderr bytes.Buffer

			args := []string{"test", "stack", "versions"}
			if tt.outputFormat == outputFormatJSON {
				args = append(args, "--output", string(outputFormatJSON))
			}

			Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, server.Client())

			if got := stderr.String(); tt.wantStderr == "" {
				if got != "" {
					t.Errorf("stderr = %q; want nil", got)
				}
			} else if got != tt.wantStderr {
				t.Errorf("stderr = %q; want %q", got, tt.wantStderr)
			}

			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("stdout = %q; want %q", got, tt.wantStdout)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		testSetConfigDir(t, t.TempDir())
		unsetEnv(t, "SCTS_TOKEN")

		var stdout, stderr bytes.Buffer
		args := []string{"test", "stack", "versions"}
		Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))

		wantStderr := "no access token configured; set SCTS_TOKEN or run `scts login`\n"
		if got := stderr.String(); got != wantStderr {
			t.Errorf("stderr = %q; want %q", got, wantStderr)
		}
	})
}

func TestListStacks(t *testing.T) {
	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	terminationDate := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	stacks := []sctsapi.StackSummary{
		{
			Id:              "stack-1",
			Name:            "first-stack",
			SplunkVersion:   "10.4",
			State:           sctsapi.RUNNING,
			CreatedAt:       createdAt,
			TerminationDate: terminationDate,
		}, {
			Id:              "stack-2",
			Name:            "second-stack",
			SplunkVersion:   "10.2",
			State:           sctsapi.ERROR,
			CreatedAt:       createdAt,
			TerminationDate: terminationDate,
		},
	}

	tests := []struct {
		name         string
		status       int
		body         any
		outputFormat outputFormat
		wantStderr   string
		wantStdout   string
	}{
		{
			name:         "success text",
			status:       200,
			body:         sctsapi.StackListResponse{Stacks: stacks},
			outputFormat: outputFormatText,
			wantStdout: `ID      Name         SplunkVersion State   CreatedAt           TerminationDate
stack-1 first-stack  10.4          RUNNING 2026-01-01 00:00:00 2026-01-02 00:00:00
stack-2 second-stack 10.2          ERROR   2026-01-01 00:00:00 2026-01-02 00:00:00
`,
		},
		{
			name:         "success json",
			status:       200,
			body:         sctsapi.StackListResponse{Stacks: stacks},
			outputFormat: outputFormatJSON,
			wantStdout: `{
    "stacks": [
        {
            "id": "stack-1",
            "name": "first-stack",
            "splunkVersion": "10.4",
            "state": "RUNNING",
            "createdAt": "2026-01-01T00:00:00Z",
            "terminationDate": "2026-01-02T00:00:00Z"
        },
        {
            "id": "stack-2",
            "name": "second-stack",
            "splunkVersion": "10.2",
            "state": "ERROR",
            "createdAt": "2026-01-01T00:00:00Z",
            "terminationDate": "2026-01-02T00:00:00Z"
        }
    ]
}
`,
		},
		{
			name:       "401",
			status:     401,
			body:       sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantStderr: "unauthorized: invalid bearer token\n",
		},
		{
			name:       "403",
			status:     403,
			body:       sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantStderr: "forbidden: user not whitelisted\n",
		},
		{
			name:       "500",
			status:     500,
			body:       sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantStderr: "server error: internal error\n",
		},
		{
			name:       "unexpected status",
			status:     418,
			wantStderr: "unexpected response status code: 418\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testSetConfigDir(t, t.TempDir())
			unsetEnv(t, "SCTS_TOKEN")
			t.Setenv("SCTS_TOKEN", "test-token")

			server := newTestServer(t, http.MethodGet, "/v1/stacks", tt.status, tt.body)
			t.Setenv("SCTS_API_URL", server.URL)

			var stdout bytes.Buffer
			var stderr bytes.Buffer

			args := []string{"test", "stack", "list"}
			if tt.outputFormat == outputFormatJSON {
				args = append(args, "--output", string(outputFormatJSON))
			}

			Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, server.Client())

			if got := stderr.String(); tt.wantStderr == "" {
				if got != "" {
					t.Errorf("stderr = %q; want nil", got)
				}
			} else if got != tt.wantStderr {
				t.Errorf("stderr = %q; want %q", got, tt.wantStderr)
			}

			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("stdout = %q; want %q", got, tt.wantStdout)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		testSetConfigDir(t, t.TempDir())
		unsetEnv(t, "SCTS_TOKEN")

		var stdout, stderr bytes.Buffer
		args := []string{"test", "stack", "list"}
		Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))

		wantStderr := "no access token configured; set SCTS_TOKEN or run `scts login`\n"
		if got := stderr.String(); got != wantStderr {
			t.Errorf("stderr = %q; want %q", got, wantStderr)
		}
	})
}

func TestGetStack(t *testing.T) {
	const stackID = "stack-123"

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	terminationDate := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	stackWithoutAccessDetails := sctsapi.StackDetail{
		Id:              stackID,
		Name:            "my-stack",
		SplunkVersion:   "10.4",
		State:           sctsapi.RUNNING,
		CreatedAt:       createdAt,
		TerminationDate: terminationDate,
	}

	stackWithAccessDetails := sctsapi.StackDetail{
		Id:              stackID,
		Name:            "my-stack",
		SplunkVersion:   "10.4",
		State:           sctsapi.RUNNING,
		CreatedAt:       createdAt,
		TerminationDate: terminationDate,
		StackAccessDetails: &sctsapi.StackAccessDetails{
			Url:      "https://stack-123.splunkcloud.com",
			Username: "admin",
			Password: "generated-password",
		},
	}

	tests := []struct {
		name         string
		status       int
		body         any
		outputFormat outputFormat
		wantStderr   string
		wantStdout   string
	}{
		{
			name:         "success without access details, text",
			status:       200,
			outputFormat: outputFormatText,
			body:         stackWithoutAccessDetails,
			wantStdout: `ID              stack-123
Name            my-stack
SplunkVersion   10.4
State           RUNNING
CreatedAt       2026-01-01 00:00:00
TerminationDate 2026-01-02 00:00:00
`,
		},
		{
			name:         "success without access details, json",
			status:       200,
			outputFormat: outputFormatJSON,
			body:         stackWithoutAccessDetails,
			wantStdout: `{
    "id": "stack-123",
    "name": "my-stack",
    "splunkVersion": "10.4",
    "state": "RUNNING",
    "createdAt": "2026-01-01T00:00:00Z",
    "terminationDate": "2026-01-02T00:00:00Z"
}
`,
		},
		{
			name:         "success with access details, text",
			status:       200,
			outputFormat: outputFormatText,
			body:         stackWithAccessDetails,
			wantStdout: `ID              stack-123
Name            my-stack
SplunkVersion   10.4
State           RUNNING
CreatedAt       2026-01-01 00:00:00
TerminationDate 2026-01-02 00:00:00
URL             https://stack-123.splunkcloud.com
Username        admin
Password        generated-password
`,
		},
		{
			name:         "success with access details, json",
			status:       200,
			outputFormat: outputFormatJSON,
			body:         stackWithAccessDetails,
			wantStdout: `{
    "id": "stack-123",
    "name": "my-stack",
    "splunkVersion": "10.4",
    "state": "RUNNING",
    "createdAt": "2026-01-01T00:00:00Z",
    "terminationDate": "2026-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://stack-123.splunkcloud.com",
        "username": "admin",
        "password": "generated-password"
    }
}
`,
		},
		{
			name:       "401",
			status:     401,
			body:       sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantStderr: "unauthorized: invalid bearer token\n",
		},
		{
			name:       "403",
			status:     403,
			body:       sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantStderr: "forbidden: user not whitelisted\n",
		},
		{
			name:       "404",
			status:     404,
			body:       sctsapi.ServiceError{Code: "NotFound", Message: "stack does not exist"},
			wantStderr: "not found: stack does not exist\n",
		},
		{
			name:       "500",
			status:     500,
			body:       sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantStderr: "server error: internal error\n",
		},
		{
			name:       "unexpected status",
			status:     418,
			wantStderr: "unexpected response status code: 418\n",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			testSetConfigDir(t, t.TempDir())
			unsetEnv(t, "SCTS_TOKEN")
			t.Setenv("SCTS_TOKEN", "test-token")

			server := newTestServer(t, http.MethodGet, fmt.Sprintf("/v1/stacks/%s", stackID), tt.status, tt.body)
			t.Setenv("SCTS_API_URL", server.URL)

			var stdout bytes.Buffer
			var stderr bytes.Buffer

			args := []string{"test", "stack", "get", stackID}
			if tt.outputFormat == outputFormatJSON {
				args = append(args, "--output", string(outputFormatJSON))
			}

			Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, server.Client())

			if got := stderr.String(); tt.wantStderr == "" {
				if got != "" {
					t.Errorf("stderr = %q; want nil", got)
				}
			} else if got != tt.wantStderr {
				t.Errorf("stderr = %q; want %q", got, tt.wantStderr)
			}

			if got := stdout.String(); got != tt.wantStdout {
				t.Errorf("stdout = %q; want %q", got, tt.wantStdout)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		testSetConfigDir(t, t.TempDir())
		unsetEnv(t, "SCTS_TOKEN")

		var stdout, stderr bytes.Buffer
		args := []string{"test", "stack", "get", stackID}
		Run(t.Context(), "test-version", args, noUseReader{t}, &stdout, &stderr, noUseHTTPClient(t))

		wantStderr := "no access token configured; set SCTS_TOKEN or run `scts login`\n"
		if got := stderr.String(); got != wantStderr {
			t.Errorf("stderr = %q; want %q", got, wantStderr)
		}
	})
}
