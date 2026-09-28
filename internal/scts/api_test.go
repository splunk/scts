package scts

import (
	"bytes"
	"encoding/json"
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
			if err := json.NewEncoder(w).Encode(body); err != nil {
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
func mustMarshalSliceJSON[T any](t *testing.T, vals []T) string {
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
		wantErr      string
		wantOutput   string
	}{
		{
			name:         "success text",
			status:       200,
			body:         sctsapi.StackVersionsResponse{Versions: versions},
			outputFormat: outputFormatText,
			wantOutput:   mustMarshalSlice(t, versions),
		},
		{
			name:         "success json",
			status:       200,
			body:         sctsapi.StackVersionsResponse{Versions: versions},
			outputFormat: outputFormatJSON,
			wantOutput:   mustMarshalSliceJSON(t, versions),
		},
		{
			name:    "401",
			status:  401,
			body:    sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantErr: "unauthorized: invalid bearer token",
		},
		{
			name:    "403",
			status:  403,
			body:    sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantErr: "forbidden: user not whitelisted",
		},
		{
			name:    "500",
			status:  500,
			body:    sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantErr: "server error: internal error",
		},
		{
			name:    "unexpected status",
			status:  418,
			wantErr: "unexpected response status code: 418",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTestServer(t, http.MethodGet, "/v1/stacks/versions", tt.status, tt.body)

			outputFormat := tt.outputFormat
			if outputFormat == "" {
				outputFormat = outputFormatText
			}

			var buf bytes.Buffer
			s := sctsCLI{
				apiURL:       server.URL,
				token:        "test-token",
				httpClient:   http.DefaultClient,
				stdout:       &buf,
				outputFormat: outputFormat,
			}

			err := s.getVersions(t.Context())

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("getVersions() error = %v; want nil", err)
				}
			} else if err == nil || err.Error() != tt.wantErr {
				t.Errorf("getVersions() error = %v; want %q", err, tt.wantErr)
			}

			if got := buf.String(); got != tt.wantOutput {
				t.Errorf("stdout = %q; want %q", got, tt.wantOutput)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		var buf bytes.Buffer
		s := sctsCLI{
			apiURL:     "http://unused.invalid",
			token:      "",
			httpClient: noUseHTTPClient(t),
			stdout:     &buf,
		}

		err := s.getVersions(t.Context())
		wantErr := "no access token configured; set SCTS_TOKEN or run `scts login`"
		if err == nil || err.Error() != wantErr {
			t.Errorf("getVersions() error = %v; want %q", err, wantErr)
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
		wantErr      string
		wantOutput   string
	}{
		{
			name:         "success text",
			status:       200,
			body:         sctsapi.StackListResponse{Stacks: stacks},
			outputFormat: outputFormatText,
			wantOutput:   mustMarshalSlice(t, stacks),
		},
		{
			name:         "success json",
			status:       200,
			body:         sctsapi.StackListResponse{Stacks: stacks},
			outputFormat: outputFormatJSON,
			wantOutput:   mustMarshalSliceJSON(t, stacks),
		},
		{
			name:    "401",
			status:  401,
			body:    sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantErr: "unauthorized: invalid bearer token",
		},
		{
			name:    "403",
			status:  403,
			body:    sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantErr: "forbidden: user not whitelisted",
		},
		{
			name:    "500",
			status:  500,
			body:    sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantErr: "server error: internal error",
		},
		{
			name:    "unexpected status",
			status:  418,
			wantErr: "unexpected response status code: 418",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTestServer(t, http.MethodGet, "/v1/stacks", tt.status, tt.body)

			outputFormat := tt.outputFormat
			if outputFormat == "" {
				outputFormat = outputFormatText
			}

			var buf bytes.Buffer
			s := sctsCLI{
				apiURL:       server.URL,
				token:        "test-token",
				httpClient:   http.DefaultClient,
				stdout:       &buf,
				outputFormat: outputFormat,
			}

			err := s.listStacks(t.Context())

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("listStacks() error = %v; want nil", err)
				}
			} else if err == nil || err.Error() != tt.wantErr {
				t.Errorf("listStacks() error = %v; want %q", err, tt.wantErr)
			}

			if got := buf.String(); got != tt.wantOutput {
				t.Errorf("stdout = %q; want %q", got, tt.wantOutput)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		var buf bytes.Buffer
		s := sctsCLI{
			apiURL:     "http://unused.invalid",
			token:      "",
			httpClient: noUseHTTPClient(t),
			stdout:     &buf,
		}

		err := s.listStacks(t.Context())
		wantErr := "no access token configured; set SCTS_TOKEN or run `scts login`"
		if err == nil || err.Error() != wantErr {
			t.Errorf("listStacks() error = %v; want %q", err, wantErr)
		}
	})
}

func TestGetStack(t *testing.T) {
	const stackID = "stack-123"

	createdAt := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	terminationDate := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)

	// stackFlatObject mirrors the unexported anonymous struct built inline by
	// sctsCLI.getStack, so that textoutput.MarshalElement produces the same
	// output shape for the wantOutput values below.
	type stackFlatObject struct {
		CreatedAt       time.Time
		Id              string
		Name            string
		SplunkVersion   string
		State           sctsapi.StackState
		TerminationDate time.Time
		Url             *string
		Username        *string
		Password        *string
	}

	tests := []struct {
		name         string
		status       int
		body         any
		outputFormat outputFormat
		wantErr      string
		wantOutput   string
	}{
		{
			name:         "success without access details, text",
			status:       200,
			outputFormat: outputFormatText,
			body: sctsapi.StackDetail{
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				CreatedAt:       createdAt,
				TerminationDate: terminationDate,
			},
			wantOutput: mustMarshalElement(t, stackFlatObject{
				CreatedAt:       createdAt,
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				TerminationDate: terminationDate,
			}),
		},
		{
			name:         "success without access details, json",
			status:       200,
			outputFormat: outputFormatJSON,
			body: sctsapi.StackDetail{
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				CreatedAt:       createdAt,
				TerminationDate: terminationDate,
			},
			wantOutput: mustMarshalElementJSON(t, stackFlatObject{
				CreatedAt:       createdAt,
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				TerminationDate: terminationDate,
			}),
		},
		{
			name:         "success with access details, text",
			status:       200,
			outputFormat: outputFormatText,
			body: sctsapi.StackDetail{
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
			},
			wantOutput: mustMarshalElement(t, stackFlatObject{
				CreatedAt:       createdAt,
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				TerminationDate: terminationDate,
				Url:             new("https://stack-123.splunkcloud.com"),
				Username:        new("admin"),
				Password:        new("generated-password"),
			}),
		},
		{
			name:         "success with access details, json",
			status:       200,
			outputFormat: outputFormatJSON,
			body: sctsapi.StackDetail{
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
			},
			wantOutput: mustMarshalElementJSON(t, stackFlatObject{
				CreatedAt:       createdAt,
				Id:              stackID,
				Name:            "my-stack",
				SplunkVersion:   "10.4",
				State:           sctsapi.RUNNING,
				TerminationDate: terminationDate,
				Url:             new("https://stack-123.splunkcloud.com"),
				Username:        new("admin"),
				Password:        new("generated-password"),
			}),
		},
		{
			name:    "401",
			status:  401,
			body:    sctsapi.ServiceError{Code: "Unauthorized", Message: "invalid bearer token"},
			wantErr: "unauthorized: invalid bearer token",
		},
		{
			name:    "403",
			status:  403,
			body:    sctsapi.ServiceError{Code: "Forbidden", Message: "user not whitelisted"},
			wantErr: "forbidden: user not whitelisted",
		},
		{
			name:    "404",
			status:  404,
			body:    sctsapi.ServiceError{Code: "NotFound", Message: "stack does not exist"},
			wantErr: "not found: stack does not exist",
		},
		{
			name:    "500",
			status:  500,
			body:    sctsapi.ServiceError{Code: "InternalServerError", Message: "internal error"},
			wantErr: "server error: internal error",
		},
		{
			name:    "unexpected status",
			status:  418,
			wantErr: "unexpected response status code: 418",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := newTestServer(t, http.MethodGet, fmt.Sprintf("/v1/stacks/%s", stackID), tt.status, tt.body)

			outputFormat := tt.outputFormat
			if outputFormat == "" {
				outputFormat = outputFormatText
			}

			var buf bytes.Buffer
			s := sctsCLI{
				apiURL:       server.URL,
				token:        "test-token",
				httpClient:   http.DefaultClient,
				stdout:       &buf,
				outputFormat: outputFormat,
			}

			err := s.getStack(t.Context(), stackID)

			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("getStack() error = %v; want nil", err)
				}
			} else if err == nil || err.Error() != tt.wantErr {
				t.Errorf("getStack() error = %v; want %q", err, tt.wantErr)
			}

			if got := buf.String(); got != tt.wantOutput {
				t.Errorf("stdout = %q; want %q", got, tt.wantOutput)
			}
		})
	}

	t.Run("missing token", func(t *testing.T) {
		var buf bytes.Buffer
		s := sctsCLI{
			apiURL:     "http://unused.invalid",
			token:      "",
			httpClient: noUseHTTPClient(t),
			stdout:     &buf,
		}

		err := s.getStack(t.Context(), stackID)
		wantErr := "no access token configured; set SCTS_TOKEN or run `scts login`"
		if err == nil || err.Error() != wantErr {
			t.Errorf("getStack() error = %v; want %q", err, wantErr)
		}
	})
}
