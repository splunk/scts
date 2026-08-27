package scts

import (
	"strings"
	"testing"
)

func TestClassifySource(t *testing.T) {
	tests := []struct {
		name                    string
		cliSet, envSet, fileSet bool
		want                    configSource
	}{
		{name: "flag wins over everything", cliSet: true, envSet: true, fileSet: true, want: sourceFlag},
		{name: "env wins over config file", cliSet: false, envSet: true, fileSet: true, want: sourceEnv},
		{name: "config file used alone", cliSet: false, envSet: false, fileSet: true, want: sourceConfigFile},
		{name: "default when nothing set", cliSet: false, envSet: false, fileSet: false, want: sourceDefault},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := classifySource(tt.cliSet, tt.envSet, tt.fileSet)
			if got != tt.want {
				t.Errorf("classifySource() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestFlagProvided(t *testing.T) {
	tests := []struct {
		name string
		args []string
		flag string
		want bool
	}{
		{name: "long form present", args: []string{"scts", "--timeout", "5"}, flag: "timeout", want: true},
		{name: "long form with equals", args: []string{"scts", "--timeout=5"}, flag: "timeout", want: true},
		{name: "short form present", args: []string{"scts", "-timeout", "5"}, flag: "timeout", want: true},
		{name: "not present", args: []string{"scts", "stack", "list"}, flag: "timeout", want: false},
		{name: "different flag present", args: []string{"scts", "--output", "json"}, flag: "timeout", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := flagProvided(tt.args, tt.flag)
			if got != tt.want {
				t.Errorf("flagProvided() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestRedactedPresence(t *testing.T) {
	if got := redactedPresence(""); got != "<unset>" {
		t.Errorf("redactedPresence(\"\") = %q; want <unset>", got)
	}
	if got := redactedPresence("super-secret"); got != "<set>" {
		t.Errorf("redactedPresence(secret) = %q; want <set>", got)
	}
	if got := redactedPresence("a"); got != redactedPresence("a-much-longer-secret-value") {
		t.Errorf("redactedPresence() output varies with input length; want a fixed placeholder regardless of input")
	}
}

func TestFormatDebugConfigNoColorOmitsEscapeCodes(t *testing.T) {
	entries := []debugEntry{{name: "timeout", value: "30", source: sourceConfigFile}}
	out := formatDebugConfig(entries, true)
	if strings.Contains(out, "\x1b[") {
		t.Errorf("formatDebugConfig(noColor=true) contains ANSI escape codes: %q", out)
	}
	if !strings.Contains(out, "timeout") || !strings.Contains(out, "30") || !strings.Contains(out, "config file") {
		t.Errorf("formatDebugConfig() = %q; missing expected fields", out)
	}
}

func TestFormatDebugConfigColorIncludesEscapeCodes(t *testing.T) {
	entries := []debugEntry{{name: "timeout", value: "30", source: sourceFlag}}
	out := formatDebugConfig(entries, false)
	if !strings.Contains(out, "\x1b[") {
		t.Errorf("formatDebugConfig(noColor=false) missing ANSI escape codes: %q", out)
	}
}

func TestFormatDebugConfigNeverContainsTokenValue(t *testing.T) {
	const secret = "super-secret-token-value"
	entries := []debugEntry{{name: "token", value: redactedPresence(secret), source: sourceEnv}}
	out := formatDebugConfig(entries, true)
	if strings.Contains(out, secret) {
		t.Errorf("formatDebugConfig() leaked token value: %q", out)
	}
}
