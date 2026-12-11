package scts

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/splunk/scts/internal/sctsapi"
	"github.com/splunk/scts/internal/textoutput"
)

func newTestStrictServer(t *testing.T, handler *stackAPIHandler) *httptest.Server {
	handler.t = t
	h := sctsapi.Handler(sctsapi.NewStrictHandler(handler, nil))
	return httptest.NewTestServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			t.Errorf("Authorization header = %q; want %q", got, "Bearer test-token")
		}
		h.ServeHTTP(w, r)
	}))
}

type stackAPIHandler struct {
	t *testing.T

	listStacks        func(ctx context.Context, request sctsapi.ListStacksRequestObject) (sctsapi.ListStacksResponseObject, error)
	createStack       func(ctx context.Context, request sctsapi.CreateStackRequestObject) (sctsapi.CreateStackResponseObject, error)
	listStackVersions func(ctx context.Context, request sctsapi.ListStackVersionsRequestObject) (sctsapi.ListStackVersionsResponseObject, error)
	deleteStack       func(ctx context.Context, request sctsapi.DeleteStackRequestObject) (sctsapi.DeleteStackResponseObject, error)
	getStack          func(ctx context.Context, request sctsapi.GetStackRequestObject) (sctsapi.GetStackResponseObject, error)
}

func (h *stackAPIHandler) ListStacks(ctx context.Context, request sctsapi.ListStacksRequestObject) (sctsapi.ListStacksResponseObject, error) {
	if h.listStacks == nil {
		h.t.Errorf("unexpected call to ListStacks")
		return nil, errors.New("unexpected call")
	}
	return h.listStacks(ctx, request)
}

func (h *stackAPIHandler) CreateStack(ctx context.Context, request sctsapi.CreateStackRequestObject) (sctsapi.CreateStackResponseObject, error) {
	if h.createStack == nil {
		h.t.Errorf("unexpected call to CreateStack")
		return nil, errors.New("unexpected call")
	}
	return h.createStack(ctx, request)
}

func (h *stackAPIHandler) ListStackVersions(ctx context.Context, request sctsapi.ListStackVersionsRequestObject) (sctsapi.ListStackVersionsResponseObject, error) {
	if h.listStackVersions == nil {
		h.t.Errorf("unexpected call to ListStackVersions")
		return nil, errors.New("unexpected call")
	}
	return h.listStackVersions(ctx, request)
}

func (h *stackAPIHandler) DeleteStack(ctx context.Context, request sctsapi.DeleteStackRequestObject) (sctsapi.DeleteStackResponseObject, error) {
	if h.deleteStack == nil {
		h.t.Errorf("unexpected call to DeleteStack")
		return nil, errors.New("unexpected call")
	}
	return h.deleteStack(ctx, request)
}

func (h *stackAPIHandler) GetStack(ctx context.Context, request sctsapi.GetStackRequestObject) (sctsapi.GetStackResponseObject, error) {
	if h.getStack == nil {
		h.t.Errorf("unexpected call to GetStack")
		return nil, errors.New("unexpected call")
	}
	return h.getStack(ctx, request)
}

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

func deterministicTextOutputTimezone(t *testing.T) {
	t.Helper()
	prev := textoutput.TZ
	textoutput.TZ = time.FixedZone("UTC+2", 2*60*60)
	t.Cleanup(func() {
		textoutput.TZ = prev
	})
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

					stdin, stdout, stderr, _, end := testTerminal(t, operations)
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
	deterministicTextOutputTimezone(t)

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
stack-1 first-stack  10.4          RUNNING 2026-01-01 02:00:00 2026-01-02 02:00:00
stack-2 second-stack 10.2          ERROR   2026-01-01 02:00:00 2026-01-02 02:00:00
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

					stdin, stdout, stderr, _, end := testTerminal(t, operations)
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
	deterministicTextOutputTimezone(t)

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
CreatedAt       2026-01-01 02:00:00
TerminationDate 2026-01-02 02:00:00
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
CreatedAt       2026-01-01 02:00:00
TerminationDate 2026-01-02 02:00:00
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
        "message": "not found: stack does not exist",
        "code": "StackNotFound"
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

					stdin, stdout, stderr, _, end := testTerminal(t, operations)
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

func TestCreateStack(t *testing.T) {
	deterministicTextOutputTimezone(t)

	type getStack struct {
		final    bool
		callTime time.Time
		request  sctsapi.GetStackRequestObject
		response sctsapi.GetStackResponseObject
	}

	now := func() time.Time {
		// For portability use UTC, since we hardcode (in testcase results)
		// the printed form of the time.
		return time.Now().UTC()
	}

	stackSummary := func(version string, state sctsapi.StackState) sctsapi.StackSummary {
		return sctsapi.StackSummary{
			CreatedAt:       now(),
			Id:              "foo-1",
			Name:            "foo",
			SplunkVersion:   version,
			State:           state,
			TerminationDate: now().Add(time.Hour * 24),
		}
	}

	stackDetail := func(version string, state sctsapi.StackState) sctsapi.StackDetail {
		out := sctsapi.StackDetail{
			CreatedAt:       now(),
			Id:              "foo-1",
			Name:            "foo",
			SplunkVersion:   version,
			State:           state,
			TerminationDate: now().Add(time.Hour * 24),
		}
		if state != sctsapi.CREATING {
			out.StackAccessDetails = &sctsapi.StackAccessDetails{
				Username: "admin",
				Password: "password",
				Url:      "https://example.com",
			}
		}
		return out
	}

	const statePollingDone = "polling-done"

	cases := []struct {
		name string

		createStackRequest sctsapi.CreateStackRequestObject

		// In func, such that time.Now() executes in a synctest bubble.
		createStackResponse func() sctsapi.CreateStackResponseObject
		getStackRequests    func() []getStack

		getVersionsResponse sctsapi.ListStackVersionsResponseObject

		args               []string
		terminalOperations map[outputFormat][]operation
		wantExitCode       int
	}{
		{
			name: "schedule stack creation",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "stack ready on first request",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.RUNNING)},
				}}
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `Stack up and running; details:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
URL             https://example.com
Username        admin
Password        password
`,
					},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "RUNNING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://example.com",
        "username": "admin",
        "password": "password"
    }
}
`,
					},
				},
			},
		},
		{
			name: "stack RUNNING after create stack",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.RUNNING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.RUNNING)},
				}}
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `Stack up and running; details:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
URL             https://example.com
Username        admin
Password        password
`,
					},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "RUNNING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://example.com",
        "username": "admin",
        "password": "password"
    }
}
`,
					},
				},
			},
		},
		{
			name: "stack created after few check requests",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				var out []getStack
				for i := range 10 {
					out = append(out, getStack{
						callTime: now().Add(time.Duration(i) * time.Minute),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail("10.6", sctsapi.CREATING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(60)},
						},
					})
				}
				out = append(out, getStack{
					final:    true,
					callTime: now().Add(time.Minute * 10),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.RUNNING)},
				})
				return out
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `Stack up and running; details:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
URL             https://example.com
Username        admin
Password        password
`,
					},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "RUNNING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://example.com",
        "username": "admin",
        "password": "password"
    }
}
`,
					},
				},
			},
		},

		{
			name: "Retry-After header",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{
					{
						callTime: now(),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail("10.6", sctsapi.CREATING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(30)},
						},
					},
					{
						callTime: now().Add(30 * time.Second),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail("10.6", sctsapi.CREATING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(90)},
						},
					},
					{
						final:    true,
						callTime: now().Add(120 * time.Second),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.RUNNING)},
					},
				}
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `Stack up and running; details:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
URL             https://example.com
Username        admin
Password        password
`,
					},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "RUNNING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://example.com",
        "username": "admin",
        "password": "password"
    }
}
`,
					},
				},
			},
		},
		{
			// Should not happen in practice, but just to be on the safe side.
			name: "missing Retry-After header",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{
					{
						callTime: now(),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.CREATING)},
					},
					{
						final:    true,
						callTime: now().Add(fallbackPollInterval),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{Body: stackDetail("10.6", sctsapi.RUNNING)},
					},
				}
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `Stack up and running; details:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
URL             https://example.com
Username        admin
Password        password
`,
					},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "RUNNING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z",
    "stackAccessDetails": {
        "url": "https://example.com",
        "username": "admin",
        "password": "password"
    }
}
`,
					},
				},
			},
		},
		{
			name: "explicit latest version",
			args: []string{"scts", "stack", "create", "--splunk-version", "latest"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: nil},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "explicit version",
			args: []string{"scts", "stack", "create", "--splunk-version", "10.3"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: new("10.3")},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.3", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.3
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.3",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "beta requested and available",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: new("10.8")},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.8", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions200JSONResponse{
				Versions: []sctsapi.SplunkVersion{
					{
						BuildVersion: "10.8",
						ReleaseName:  "10.8",
						Status:       sctsapi.Unreleased,
					},
					{
						BuildVersion: "10.6",
						ReleaseName:  "10.6",
						Status:       sctsapi.Released,
					},
				},
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.8
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.8",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "beta requested and unavailable",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: new("10.6")},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions200JSONResponse{
				Versions: []sctsapi.SplunkVersion{{
					BuildVersion: "10.6",
					ReleaseName:  "10.6",
					Status:       sctsapi.Released,
				}},
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "no beta release available at this time\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "no beta release available at this time",
        "code": "BetaReleaseUnavailable"
    }
}
`},
				},
			},
		},
		{
			name: "beta-then-latest beta available",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta-then-latest"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: new("10.8")},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.8", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions200JSONResponse{
				Versions: []sctsapi.SplunkVersion{
					{
						BuildVersion: "10.8",
						ReleaseName:  "10.8",
						Status:       sctsapi.Unreleased,
					},
					{
						BuildVersion: "10.6",
						ReleaseName:  "10.6",
						Status:       sctsapi.Released,
					},
				},
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.8
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.8",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "beta-then-latest beta unavailable",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta-then-latest"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{SplunkVersion: nil},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions200JSONResponse{
				Versions: []sctsapi.SplunkVersion{
					{
						BuildVersion: "10.6",
						ReleaseName:  "10.6",
						Status:       sctsapi.Released,
					},
				},
			},

			wantExitCode: 0,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
`,
					},
				},
				outputFormatJSON: []operation{
					{
						typ: opTypeStdout,
						data: `{
    "id": "foo-1",
    "name": "foo",
    "splunkVersion": "10.6",
    "state": "CREATING",
    "createdAt": "2000-01-01T00:00:00Z",
    "terminationDate": "2000-01-02T00:00:00Z"
}
`,
					},
				},
			},
		},
		{
			name: "list stack versions unauthorized",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions401JSONResponse{
				UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid token"},
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "unauthorized: invalid token\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "unauthorized: invalid token"
    }
}
`},
				},
			},
		},
		{
			name: "list stack versions forbidden",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions403JSONResponse{
				ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "insufficient permissions"},
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "forbidden: insufficient permissions\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "forbidden: insufficient permissions"
    }
}
`},
				},
			},
		},
		{
			name: "list stack versions server error",
			args: []string{"scts", "stack", "create", "--splunk-version", "beta"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack { return []getStack{} },
			getVersionsResponse: sctsapi.ListStackVersions500JSONResponse{
				InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal failure"},
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "server error: internal failure\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "server error: internal failure"
    }
}
`},
				},
			},
		},
		{
			name: "create stack bad request",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack400JSONResponse{
					BadRequestJSONResponse: sctsapi.BadRequestJSONResponse{Message: "invalid splunk version"},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "bad request: invalid splunk version\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "bad request: invalid splunk version"
    }
}
`},
				},
			},
		},
		{
			name: "create stack invalid splunk version",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack400JSONResponse{
					BadRequestJSONResponse: sctsapi.BadRequestJSONResponse{
						Message: "invalid splunk version",
						Code:    "InvalidSplunkVersion",
					},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: {
					{typ: opTypeStderr, data: "bad request: invalid splunk version\n"},
				},
				outputFormatJSON: {
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "bad request: invalid splunk version",
        "code": "InvalidSplunkVersion"
    }
}
`},
				},
			},
		},
		{
			name: "create stack unauthorized",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack401JSONResponse{
					UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid token"},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "unauthorized: invalid token\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "unauthorized: invalid token"
    }
}
`},
				},
			},
		},
		{
			name: "create stack forbidden",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack403JSONResponse{
					ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "insufficient permissions"},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "forbidden: insufficient permissions\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "forbidden: insufficient permissions"
    }
}
`},
				},
			},
		},
		{
			name: "create stack conflict",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack409JSONResponse{
					ConflictJSONResponse: sctsapi.ConflictJSONResponse{Message: "Max stacks limit reached", Code: "MaxStacksLimitReached"},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "conflict: Max stacks limit reached\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "conflict: Max stacks limit reached",
        "code": "MaxStacksLimitReached"
    }
}
`},
				},
			},
		},
		{
			name: "create stack server error",
			args: []string{"scts", "stack", "create"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack500JSONResponse{
					InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal failure"},
				}
			},
			getStackRequests: func() []getStack { return []getStack{} },

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{typ: opTypeStderr, data: "server error: internal failure\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "server error: internal failure"
    }
}
`},
				},
			},
		},
		{
			name: "get stack unauthorized while waiting",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack401JSONResponse{
						UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid token"},
					},
				}}
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: "unauthorized: invalid token\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "unauthorized: invalid token"
    }
}
`},
				},
			},
		},
		{
			name: "get stack forbidden while waiting",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack403JSONResponse{
						ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "insufficient permissions"},
					},
				}}
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: "forbidden: insufficient permissions\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "forbidden: insufficient permissions"
    }
}
`},
				},
			},
		},
		{
			name: "get stack not found while waiting",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack404JSONResponse{
						NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"},
					},
				}}
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: "stack deleted during creation: stack not found\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "stack deleted during creation: stack not found"
    }
}
`},
				},
			},
		},
		{
			name: "get stack server error while waiting",
			args: []string{"scts", "stack", "create", "--wait"},

			createStackRequest: sctsapi.CreateStackRequestObject{
				Body: &sctsapi.CreateStackJSONRequestBody{},
			},
			createStackResponse: func() sctsapi.CreateStackResponseObject {
				return sctsapi.CreateStack202JSONResponse(stackSummary("10.6", sctsapi.CREATING))
			},
			getStackRequests: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack500JSONResponse{
						InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal failure"},
					},
				}}
			},

			wantExitCode: 1,
			terminalOperations: map[outputFormat][]operation{
				outputFormatText: []operation{
					{
						typ: opTypeStdout,
						data: `Stack creation scheduled
ID              foo-1
Name            foo
SplunkVersion   10.6
State           CREATING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Waiting for stack to be in RUNNING state
`,
					},
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: "server error: internal failure\n"},
				},
				outputFormatJSON: []operation{
					{typ: opTypeState, data: statePollingDone},
					{typ: opTypeStderr, data: `{
    "error": {
        "message": "server error: internal failure"
    }
}
`},
				},
			},
		},
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			for outputFormat, operations := range tt.terminalOperations {
				t.Run(string(outputFormat), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						stdin, stdout, stderr, setState, end := testTerminal(t, operations)

						var (
							createStackCalled       = false
							listStackVersionsCalled = false
							getStackRequests        = tt.getStackRequests()
							createStackResponse     = tt.createStackResponse()
						)
						srv := newTestStrictServer(t, &stackAPIHandler{
							createStack: func(ctx context.Context, request sctsapi.CreateStackRequestObject) (sctsapi.CreateStackResponseObject, error) {
								if createStackCalled {
									t.Error("createStack called more than once")
									return nil, errors.New("unexpected createStack call")
								}
								createStackCalled = true
								if diff := cmp.Diff(tt.createStackRequest, request); diff != "" {
									t.Errorf("CreateStack request mismatch (-want +got):\n%s", diff)
								}
								return createStackResponse, nil
							},
							getStack: func(ctx context.Context, request sctsapi.GetStackRequestObject) (sctsapi.GetStackResponseObject, error) {
								if !createStackCalled {
									t.Error("getStack called before createStack")
									return nil, errors.New("unexpected getStacks call")
								}
								if len(getStackRequests) == 0 {
									t.Errorf("unexpected getStack call: %v", request)
									return nil, errors.New("unexpected getStacks call")
								}

								get := getStackRequests[0]
								getStackRequests = getStackRequests[1:]

								// We are in synctest bubble, time is deterministic.
								if now := now(); !now.Equal(get.callTime) {
									t.Errorf("getStack called at: %v; want = %v", now, get.callTime)
								}
								if diff := cmp.Diff(get.request, request); diff != "" {
									t.Errorf("GetStack request mismatch (-want +got):\n%s", diff)
								}

								if get.final {
									setState(statePollingDone)
								}

								return get.response, nil
							},
							listStackVersions: func(ctx context.Context, request sctsapi.ListStackVersionsRequestObject) (sctsapi.ListStackVersionsResponseObject, error) {
								if createStackCalled {
									t.Error("listStackVersions called after")
									return nil, errors.New("unexpected createStack call")
								}
								if tt.getVersionsResponse == nil {
									t.Error("unexpected listStackVersions call")
									return nil, errors.New("unexpected listStackVersions call")
								}
								if listStackVersionsCalled {
									t.Error("listStackVersionsCalled called more than once")
									return nil, errors.New("unexpected listStackVersions call")
								}
								listStackVersionsCalled = true
								return tt.getVersionsResponse, nil
							},
						})

						t.Setenv("SCTS_TOKEN", "test-token")
						t.Setenv("SCTS_API_URL", srv.URL)

						args := slices.Clip(tt.args)
						if outputFormat == outputFormatJSON {
							args = append(args, "--output", string(outputFormatJSON))
						}

						exitCode := Run(t.Context(), "test-version", args, stdin, stdout, stderr, srv.Client())
						end()

						if exitCode != tt.wantExitCode {
							t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
						}

						if len(getStackRequests) != 0 {
							t.Errorf("missing %v calls to getStack", getStackRequests)
						}
					})
				})
			}
		})
	}
}

func TestDeleteStack(t *testing.T) {
	deterministicTextOutputTimezone(t)

	type getStack struct {
		final    bool
		callTime time.Time
		request  sctsapi.GetStackRequestObject
		response sctsapi.GetStackResponseObject
	}

	now := func() time.Time {
		// For portability use UTC, since we hardcode (in testcase results)
		// the printed form of the time.
		return time.Now().UTC()
	}

	stackDetail := func(state sctsapi.StackState) sctsapi.StackDetail {
		out := sctsapi.StackDetail{
			CreatedAt:       now(),
			Id:              "foo-1",
			Name:            "foo",
			SplunkVersion:   "10.6",
			State:           state,
			TerminationDate: now().Add(time.Hour * 24),
		}
		if state != sctsapi.CREATING {
			out.StackAccessDetails = &sctsapi.StackAccessDetails{
				Username: "admin",
				Password: "password",
				Url:      "https://example.com",
			}
		}
		return out
	}

	type outputFormatTestCase struct {
		initialGetStack func() getStack
		operations      []operation
	}

	type testCase struct {
		name string

		deleteStackRequest  sctsapi.DeleteStackRequestObject
		deleteStackResponse sctsapi.DeleteStackResponseObject

		// In func, such that time.Now() executes in a synctest bubble.
		pollingGetStack func() []getStack

		args         []string
		outputFormat map[outputFormat]outputFormatTestCase
		wantExitCode int
	}

	const statePollingDone = "polling-done"

	cases := []testCase{
		{
			name:                "async delete",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Stack is being stopped\n"},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{{typ: opTypeStdout, data: "{}\n"}},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "wait delete single poll",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"}},
				}}
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "Stack successfully stopped and removed\n"},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "{}\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "wait delete multiple polls",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				var out []getStack
				for i := range 10 {
					out = append(out, getStack{
						callTime: now().Add(time.Duration(i) * time.Minute),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail(sctsapi.STOPPING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(60)},
						},
					})
				}
				out = append(out, getStack{
					final:    true,
					callTime: now().Add(10 * time.Minute),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"}},
				})
				return out
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "Stack successfully stopped and removed\n"},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "{}\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "Retry-After header",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				return []getStack{
					{
						callTime: now(),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail(sctsapi.STOPPING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(30)},
						},
					},
					{
						callTime: now().Add(30 * time.Second),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail(sctsapi.STOPPING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(90)},
						},
					},
					{
						final:    true,
						callTime: now().Add(120 * time.Second),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"}},
					},
				}
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "Stack successfully stopped and removed\n"},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "{}\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			// Should not happen in practice, but just to be on the safe side.
			name:                "no Retry-After header",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				return []getStack{
					{
						callTime: now(),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.STOPPING)},
					},
					{
						final:    true,
						callTime: now().Add(fallbackPollInterval),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"}},
					},
				}
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "Stack successfully stopped and removed\n"},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "{}\n"},
					},
				},
			},
			wantExitCode: 0,
		},
	}

	// Text-mode specific testcases.
	cases = append(cases, []testCase{
		{
			name:                "auto confirm",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1", "--yes"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeStdout, data: "Stack is being stopped\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "auto confirm and wait",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				return []getStack{{
					final:    true,
					callTime: now(),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack not found"}},
				}}
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--yes", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStdout, data: "Stack successfully stopped and removed\n"},
					},
				},
			},
			wantExitCode: 0,
		},
	}...)
	for _, text := range []string{"y", "Y", "yes", "YES", "Yes"} {
		cases = append(cases, testCase{
			name:                fmt.Sprintf("async delete confirmed with %v", text),
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: text + "\n"},
						{typ: opTypeStdout, data: "Stack is being stopped\n"},
					},
				},
			},
			wantExitCode: 0,
		})
	}
	cases = append(cases, []testCase{
		{
			name:                "async delete confirmed with CRLF",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "y\r\n"},
						{typ: opTypeStdout, data: "Stack is being stopped\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "async delete confirmed with whitespace",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "\t\ry\n"},
						{typ: opTypeStdout, data: "Stack is being stopped\n"},
					},
				},
			},
			wantExitCode: 0,
		},
		{
			name:                "async delete EOF while confirm",
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, err: io.EOF}, // e.g. CTRL-D
						{typ: opTypeStdout, data: "\n"},
						{typ: opTypeStderr, data: "reading from stdin: EOF\n"},
					},
				},
			},
			wantExitCode: 1,
		},
	}...)
	for _, text := range []string{"N", "n", "D", "d", "foo", "No", "no", "NO", "nO"} {
		cases = append(cases, testCase{
			name:                fmt.Sprintf("async delete not confirmed with %v", text),
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: text + "\n"},
						{typ: opTypeStderr, data: "aborted the removal of stack: foo-1\n"},
					},
				},
			},
			wantExitCode: 1,
		})
	}
	for name, tc := range map[string]struct {
		response   sctsapi.GetStackResponseObject
		wantStderr string
	}{
		"unauthorized": {
			response:   sctsapi.GetStack401JSONResponse{UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid bearer token"}},
			wantStderr: "unauthorized: invalid bearer token\n",
		},
		"forbidden": {
			response:   sctsapi.GetStack403JSONResponse{ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "user not whitelisted"}},
			wantStderr: "forbidden: user not whitelisted\n",
		},
		"not found": {
			response:   sctsapi.GetStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack does not exist"}},
			wantStderr: "not found: stack does not exist\n",
		},
		"server error": {
			response:   sctsapi.GetStack500JSONResponse{InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal error"}},
			wantStderr: "server error: internal error\n",
		},
	} {
		cases = append(cases, testCase{
			name:                fmt.Sprintf("initial get stack %v", name),
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: tc.response,
						}
					},
					operations: []operation{
						{typ: opTypeStderr, data: tc.wantStderr},
					},
				},
			},
			wantExitCode: 1,
		})
	}

	for name, tc := range map[string]struct {
		response       sctsapi.DeleteStackResponseObject
		wantStderrText string
		wantStderrJSON string
	}{
		"unauthorized": {
			response:       sctsapi.DeleteStack401JSONResponse{UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid bearer token"}},
			wantStderrText: "unauthorized: invalid bearer token\n",
			wantStderrJSON: `{
    "error": {
        "message": "unauthorized: invalid bearer token"
    }
}
`,
		},
		"forbidden": {
			response:       sctsapi.DeleteStack403JSONResponse{ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "user not whitelisted"}},
			wantStderrText: "forbidden: user not whitelisted\n",
			wantStderrJSON: `{
    "error": {
        "message": "forbidden: user not whitelisted"
    }
}
`,
		},
		"not found": {
			response:       sctsapi.DeleteStack404JSONResponse{NotFoundJSONResponse: sctsapi.NotFoundJSONResponse{Message: "stack does not exist"}},
			wantStderrText: "stack already removed: stack does not exist\n",
			wantStderrJSON: `{
    "error": {
        "message": "not found: stack does not exist",
        "code": "StackNotFound"
    }
}
`,
		},
		"server error": {
			response:       sctsapi.DeleteStack500JSONResponse{InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal error"}},
			wantStderrText: "server error: internal error\n",
			wantStderrJSON: `{
    "error": {
        "message": "server error: internal error"
    }
}
`,
		},
	} {
		cases = append(cases, testCase{
			name:                fmt.Sprintf("delete stack %v", name),
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: tc.response,
			pollingGetStack:     func() []getStack { return nil },
			args:                []string{"scts", "stack", "delete", "foo-1"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStderr, data: tc.wantStderrText},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeStderr, data: tc.wantStderrJSON},
					},
				},
			},
			wantExitCode: 1,
		})
	}
	for name, tc := range map[string]struct {
		response       sctsapi.GetStackResponseObject
		wantStderrText string
		wantStderrJSON string
	}{
		"unauthorized": {
			response:       sctsapi.GetStack401JSONResponse{UnauthorizedJSONResponse: sctsapi.UnauthorizedJSONResponse{Message: "invalid bearer token"}},
			wantStderrText: "unauthorized: invalid bearer token\n",
			wantStderrJSON: `{
    "error": {
        "message": "unauthorized: invalid bearer token"
    }
}
`,
		},
		"forbidden": {
			response:       sctsapi.GetStack403JSONResponse{ForbiddenJSONResponse: sctsapi.ForbiddenJSONResponse{Message: "user not whitelisted"}},
			wantStderrText: "forbidden: user not whitelisted\n",
			wantStderrJSON: `{
    "error": {
        "message": "forbidden: user not whitelisted"
    }
}
`,
		},
		"server error": {
			response:       sctsapi.GetStack500JSONResponse{InternalServerErrorJSONResponse: sctsapi.InternalServerErrorJSONResponse{Message: "internal error"}},
			wantStderrText: "server error: internal error\n",
			wantStderrJSON: `{
    "error": {
        "message": "server error: internal error"
    }
}
`,
		},
	} {
		cases = append(cases, testCase{
			name:                fmt.Sprintf("wait delete poll with %v", name),
			deleteStackRequest:  sctsapi.DeleteStackRequestObject{StackId: "foo-1"},
			deleteStackResponse: sctsapi.DeleteStack204Response{},
			pollingGetStack: func() []getStack {
				var out []getStack
				for i := range 3 {
					out = append(out, getStack{
						callTime: now().Add(time.Duration(i) * time.Minute),
						request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
						response: sctsapi.GetStack200JSONResponse{
							Body:    stackDetail(sctsapi.STOPPING),
							Headers: sctsapi.GetStack200ResponseHeaders{RetryAfter: new(60)},
						},
					})
				}
				out = append(out, getStack{
					final:    true,
					callTime: now().Add(3 * time.Minute),
					request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
					response: tc.response,
				})
				return out
			},
			args: []string{"scts", "stack", "delete", "foo-1", "--wait"},
			outputFormat: map[outputFormat]outputFormatTestCase{
				outputFormatText: outputFormatTestCase{
					initialGetStack: func() getStack {
						return getStack{
							callTime: now(),
							request:  sctsapi.GetStackRequestObject{StackId: "foo-1"},
							response: sctsapi.GetStack200JSONResponse{Body: stackDetail(sctsapi.RUNNING)},
						}
					},
					operations: []operation{
						{
							typ: opTypeStdout,
							data: `You are about to delete stack:
ID              foo-1
Name            foo
SplunkVersion   10.6
State           RUNNING
CreatedAt       2000-01-01 02:00:00
TerminationDate 2000-01-02 02:00:00
Confirm by typing [y|n]: `,
						},
						{typ: opTypeStdin, data: "Y\n"},
						{typ: opTypeStdout, data: "Waiting for stack to be fully stopped\n"},
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStderr, data: tc.wantStderrText},
					},
				},
				outputFormatJSON: outputFormatTestCase{
					operations: []operation{
						{typ: opTypeState, data: statePollingDone},
						{typ: opTypeStderr, data: tc.wantStderrJSON},
					},
				},
			},
			wantExitCode: 1,
		})
	}

	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			for outputFormat, ttt := range tt.outputFormat {
				t.Run(string(outputFormat), func(t *testing.T) {
					synctest.Test(t, func(t *testing.T) {
						stdin, stdout, stderr, setState, end := testTerminal(t, ttt.operations)

						var (
							initialGetStackCalled = false
							deleteStackCalled     = false
							getStackRequests      = tt.pollingGetStack()
						)

						if ttt.initialGetStack == nil {
							initialGetStackCalled = true // No initial get stack
						}

						// Handles two scenarios:
						//
						// When initialGetStack is present, asserts that API calls are in such order:
						// - GET /v1/stacks/{id} (initial get stack)
						// - POST /v1/stacks     (stack creation)
						// - GET /v1/stacks/{id} (stack polling)
						//
						// When initialGetStack is not present, asserts that API calls are in such order:
						// - POST /v1/stacks     (stack creation)
						// - GET /v1/stacks/{id} (stack polling)
						srv := newTestStrictServer(t, &stackAPIHandler{
							deleteStack: func(ctx context.Context, request sctsapi.DeleteStackRequestObject) (sctsapi.DeleteStackResponseObject, error) {
								if !initialGetStackCalled {
									t.Error("deleteStack called before initial getStack")
									return nil, errors.New("unexpected deleteStack call")
								}

								if deleteStackCalled {
									t.Error("deleteStack called more than once")
									return nil, errors.New("unexpected deleteStack call")
								}
								deleteStackCalled = true

								if diff := cmp.Diff(tt.deleteStackRequest, request); diff != "" {
									t.Errorf("deleteStack request mismatch (-want +got):\n%s", diff)
								}
								return tt.deleteStackResponse, nil
							},
							getStack: func(ctx context.Context, request sctsapi.GetStackRequestObject) (sctsapi.GetStackResponseObject, error) {
								var get getStack
								if !initialGetStackCalled {
									get = ttt.initialGetStack()
									initialGetStackCalled = true
								} else {
									if !deleteStackCalled {
										t.Error("getStack called before deleteStack")
										return nil, errors.New("unexpected getStacks call")
									}
									if len(getStackRequests) == 0 {
										t.Errorf("unexpected getStack call: %v", request)
										return nil, errors.New("unexpected getStacks call")
									}

									get = getStackRequests[0]
									getStackRequests = getStackRequests[1:]
								}

								// We are in synctest bubble, time is deterministic.
								if now := now(); !now.Equal(get.callTime) {
									t.Errorf("getStack called at: %v; want = %v", now, get.callTime)
								}
								if diff := cmp.Diff(get.request, request); diff != "" {
									t.Errorf("GetStack request mismatch (-want +got):\n%s", diff)
								}

								if get.final {
									setState(statePollingDone)
								}

								return get.response, nil
							},
						})

						t.Setenv("SCTS_TOKEN", "test-token")
						t.Setenv("SCTS_API_URL", srv.URL)

						args := slices.Clip(tt.args)
						if outputFormat == outputFormatJSON {
							args = append(args, "--output", string(outputFormatJSON))
						}

						exitCode := Run(t.Context(), "test-version", args, stdin, stdout, stderr, srv.Client())
						end()

						if exitCode != tt.wantExitCode {
							t.Errorf("got exit code = %v; want = %v", exitCode, tt.wantExitCode)
						}

						if len(getStackRequests) != 0 {
							t.Errorf("missing %v calls to getStack", getStackRequests)
						}
					})
				})
			}
		})
	}
}
