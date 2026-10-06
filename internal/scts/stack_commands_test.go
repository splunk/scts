package scts

import (
	"encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/splunk/scts/internal/sctsapi"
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

func TestGetVersions(t *testing.T) {
	versions := []sctsapi.SplunkVersion{
		{BuildVersion: "10.4", ReleaseName: "Twix", Status: sctsapi.Released},
		{BuildVersion: "10.5+beta", ReleaseName: "Uno", Status: sctsapi.Unreleased},
	}

	tests := []struct {
		name               string
		status             int
		body               any
		wantExitCode       int
		terminalOperations map[outputFormat][]operation
	}{
		{
			name:         "success text",
			status:       200,
			body:         sctsapi.StackVersionsResponse{Versions: versions},
			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ: opTypeStdout,
					data: `BuildVersion ReleaseName Status
10.4         Twix        released
10.5+beta    Uno         unreleased
`,
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStdout,
					data: `{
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
				}},
			},
		},
		{
			name:         "401",
			status:       401,
			body:         sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unauthorized: invalid bearer token\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unauthorized: invalid bearer token"
    }
}
`,
				}},
			},
		},
		{
			name:         "403",
			status:       403,
			body:         sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "forbidden: user not whitelisted\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "forbidden: user not whitelisted"
    }
}
`,
				}},
			},
		},
		{
			name:         "500",
			status:       500,
			body:         sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "server error: internal error\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "server error: internal error"
    }
}
`,
				}},
			},
		},
		{
			name:         "unexpected status",
			status:       418,
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unexpected response status code: 418\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unexpected response status code: 418"
    }
}
`,
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for outputFormat, operations := range tt.terminalOperations {
				t.Run(string(outputFormat), func(t *testing.T) {
					testSetConfigDir(t, t.TempDir())
					t.Setenv("SCTS_TOKEN", "test-token")

					server := newTestServer(t, http.MethodGet, "/v1/stacks/versions", tt.status, tt.body)
					t.Setenv("SCTS_API_URL", server.URL)

					args := []string{"scts", "stack", "versions"}
					if outputFormat == outputFormatJSON {
						args = append(args, "--output", string(outputFormatJSON))
					}

					stdin, stdout, stderr, end := testTerminal(t, operations)
					exitCode := Run(t.Context(), "test-version", args, stdin, stdout, stderr, server.Client())
					end()
					if exitCode != tt.wantExitCode {
						t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
					}
				})
			}
		})
	}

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
		name               string
		status             int
		body               any
		wantExitCode       int
		terminalOperations map[outputFormat][]operation
	}{
		{
			name:         "success",
			status:       200,
			body:         sctsapi.StackListResponse{Stacks: stacks},
			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ: opTypeStdout,
					data: `ID      Name         SplunkVersion State   CreatedAt           TerminationDate
stack-1 first-stack  10.4          RUNNING 2026-01-01 00:00:00 2026-01-02 00:00:00
stack-2 second-stack 10.2          ERROR   2026-01-01 00:00:00 2026-01-02 00:00:00
`,
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStdout,
					data: `{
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
				}},
			},
		},
		{
			name:         "401",
			status:       401,
			body:         sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unauthorized: invalid bearer token\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unauthorized: invalid bearer token"
    }
}
`,
				}},
			},
		},
		{
			name:         "403",
			status:       403,
			body:         sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "forbidden: user not whitelisted\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "forbidden: user not whitelisted"
    }
}
`,
				}},
			},
		},
		{
			name:         "500",
			status:       500,
			body:         sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "server error: internal error\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "server error: internal error"
    }
}
`,
				}},
			},
		},
		{
			name:         "unexpected status",
			status:       418,
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unexpected response status code: 418\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unexpected response status code: 418"
    }
}
`,
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for outputFormat, operations := range tt.terminalOperations {
				t.Run(string(outputFormat), func(t *testing.T) {
					testSetConfigDir(t, t.TempDir())
					t.Setenv("SCTS_TOKEN", "test-token")

					server := newTestServer(t, http.MethodGet, "/v1/stacks", tt.status, tt.body)
					t.Setenv("SCTS_API_URL", server.URL)

					args := []string{"scts", "stack", "list"}
					if outputFormat == outputFormatJSON {
						args = append(args, "--output", string(outputFormatJSON))
					}

					stdin, stdout, stderr, end := testTerminal(t, operations)
					exitCode := Run(t.Context(), "test-version", args, stdin, stdout, stderr, server.Client())
					end()
					if exitCode != tt.wantExitCode {
						t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
					}
				})
			}
		})
	}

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
		name               string
		status             int
		body               any
		wantExitCode       int
		terminalOperations map[outputFormat][]operation
	}{
		{
			name:         "success without access details",
			status:       200,
			body:         stackWithoutAccessDetails,
			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ: opTypeStdout,
					data: `ID              stack-123
Name            my-stack
SplunkVersion   10.4
State           RUNNING
CreatedAt       2026-01-01 00:00:00
TerminationDate 2026-01-02 00:00:00
`,
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStdout,
					data: `{
    "id": "stack-123",
    "name": "my-stack",
    "splunkVersion": "10.4",
    "state": "RUNNING",
    "createdAt": "2026-01-01T00:00:00Z",
    "terminationDate": "2026-01-02T00:00:00Z"
}
`,
				}},
			},
		},
		{
			name:         "success with access details",
			status:       200,
			body:         stackWithAccessDetails,
			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ: opTypeStdout,
					data: `ID              stack-123
Name            my-stack
SplunkVersion   10.4
State           RUNNING
CreatedAt       2026-01-01 00:00:00
TerminationDate 2026-01-02 00:00:00
URL             https://stack-123.splunkcloud.com
Username        admin
Password        generated-password
`,
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStdout,
					data: `{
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
				}},
			},
		},
		{
			name:         "401",
			status:       401,
			body:         sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unauthorized: invalid bearer token\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unauthorized: invalid bearer token"
    }
}
`,
				}},
			},
		},
		{
			name:         "403",
			status:       403,
			body:         sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "forbidden: user not whitelisted\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "forbidden: user not whitelisted"
    }
}
`,
				}},
			},
		},
		{
			name:         "404",
			status:       404,
			body:         sctsapi.ServiceError{Code: "NotFound", Message: "stack does not exist"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "not found: stack does not exist\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "not found: stack does not exist"
    }
}
`,
				}},
			},
		},
		{
			name:         "500",
			status:       500,
			body:         sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "server error: internal error\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "server error: internal error"
    }
}
`,
				}},
			},
		},
		{
			name:         "unexpected status",
			status:       418,
			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{{
					typ:  opTypeStderr,
					data: "unexpected response status code: 418\n",
				}},
				outputFormatJSON: []operation{{
					typ: opTypeStderr,
					data: `{
    "error": {
        "message": "unexpected response status code: 418"
    }
}
`,
				}},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for outputFormat, operations := range tt.terminalOperations {
				t.Run(string(outputFormat), func(t *testing.T) {
					testSetConfigDir(t, t.TempDir())
					t.Setenv("SCTS_TOKEN", "test-token")

					server := newTestServer(t, http.MethodGet, fmt.Sprintf("/v1/stacks/%s", stackID), tt.status, tt.body)
					t.Setenv("SCTS_API_URL", server.URL)

					args := []string{"scts", "stack", "get", stackID}
					if outputFormat == outputFormatJSON {
						args = append(args, "--output", string(outputFormatJSON))
					}

					stdin, stdout, stderr, end := testTerminal(t, operations)
					exitCode := Run(t.Context(), "test-version", args, stdin, stdout, stderr, server.Client())
					end()
					if exitCode != tt.wantExitCode {
						t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
					}
				})
			}
		})
	}

}
