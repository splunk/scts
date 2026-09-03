package scts

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/splunk/scts/internal/textoutput"
)

type outputFormat string

func (o outputFormat) IsValid() bool {
	return slices.Contains(outputFormats, o)
}

const (
	outputFormatText outputFormat = "text"
	outputFormatJSON outputFormat = "json"
)

var outputFormats = []outputFormat{
	outputFormatText,
	outputFormatJSON,
}

var jsonOpts = json.JoinOptions(
	jsontext.WithIndent("    "),
	json.WithMarshalers(json.MarshalToFunc(func(e *jsontext.Encoder, t time.Time) error {
		// Follow format used by SCTS API for time marshalling.
		return json.MarshalEncode(e, t.Format(time.RFC3339))
	})),
)

// writeSlice writes data to out encoded in format.
func writeSlice[S ~[]T, T any](out io.Writer, format outputFormat, data S) error {
	switch format {
	case outputFormatJSON:
		if err := json.MarshalWrite(out, data, jsonOpts); err != nil {
			return fmt.Errorf("writing JSON object: %w", err)
		}
		if _, err := out.Write([]byte("\n")); err != nil {
			return fmt.Errorf("writing JSON object: %w", err)
		}
	case outputFormatText:
		if err := textoutput.MarshalSlice(out, data); err != nil {
			return fmt.Errorf("writing text result: %w", err)
		}
	default:
		panic("unreachable")
	}
	return nil
}

// writeElement writes data to out encoded in format.
func writeElement[T any](out io.Writer, format outputFormat, data T) error {
	switch format {
	case outputFormatJSON:
		if err := json.MarshalWrite(out, data, jsonOpts); err != nil {
			return fmt.Errorf("writing JSON object: %v", err)
		}
		if _, err := out.Write([]byte("\n")); err != nil {
			return fmt.Errorf("writing JSON object: %v", err)
		}
	case outputFormatText:
		if err := textoutput.MarshalElement(out, data); err != nil {
			return fmt.Errorf("writing text result: %w", err)
		}
	default:
		panic("unreachable")
	}
	return nil
}

// Success result types of CLI, used as outputs of stack commands to stdout.
//
// We define shared types that are marshalable with both encoding/json/v2 and
// internal/textoutput.
//
// JSON marshaling of these types should be as close as possible to JSON SCTS API
// responses.

type splunkVersionStatus string

const (
	splunkVersionStatusReleased   splunkVersionStatus = "released"
	splunkVersionStatusUnreleased splunkVersionStatus = "unreleased"
)

type splunkVersionResult struct {
	BuildVersion string              `json:"buildVersion"`
	ReleaseName  string              `json:"releaseName"`
	Status       splunkVersionStatus `json:"status"`
}

type splunkVersionsResult []splunkVersionResult

type stackState string

const (
	stackStateCreating stackState = "CREATING"
	stackStateError    stackState = "ERROR"
	stackStateRunning  stackState = "RUNNING"
	stackStateStopping stackState = "STOPPING"
)

type stackSummary struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	SplunkVersion   string     `json:"splunkVersion"`
	State           stackState `json:"state"`
	CreatedAt       time.Time  `json:"createdAt"`
	TerminationDate time.Time  `json:"terminationDate"`
}

type stackAccessDetails struct {
	URL      string `json:"url"`
	Username string `json:"username"`
	Password string `json:"password"`
}

type stackDetail struct {
	stackSummary
	StackAccessDetails *stackAccessDetails `json:"stackAccessDetails,omitempty" text:",embed"`
}

type stackListResult []stackSummary

// MarshalJSONTo wraps the splunkVersionsResult list inside a Versions field for forwards compatibility.
func (s splunkVersionsResult) MarshalJSONTo(e *jsontext.Encoder) error {
	return json.MarshalEncode(e, struct {
		Versions []splunkVersionResult `json:"versions"`
	}{[]splunkVersionResult(s)})
}

// MarshalJSONTo wraps the stackListResult list inside a Stacks field for forwards compatibility.
func (s stackListResult) MarshalJSONTo(e *jsontext.Encoder) error {
	return json.MarshalEncode(e, struct {
		Stacks []stackSummary `json:"stacks"`
	}{[]stackSummary(s)})
}
