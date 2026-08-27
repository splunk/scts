package scts

import (
	"fmt"
	"io"
	"os"
	"strings"
)

type configSource int

const (
	sourceDefault configSource = iota
	sourceConfigFile
	sourceEnv
	sourceFlag
)

func (s configSource) label() string {
	switch s {
	case sourceFlag:
		return "flag"
	case sourceEnv:
		return "env"
	case sourceConfigFile:
		return "config file"
	default:
		return "default"
	}
}

func (s configSource) ansiColor() string {
	switch s {
	case sourceFlag:
		return "\x1b[32m" // green
	case sourceEnv:
		return "\x1b[33m" // yellow
	case sourceConfigFile:
		return "\x1b[36m" // cyan
	default:
		return "\x1b[90m" // gray
	}
}

const ansiReset = "\x1b[0m"

func classifySource(cliSet, envSet, fileSet bool) configSource {
	switch {
	case cliSet:
		return sourceFlag
	case envSet:
		return sourceEnv
	case fileSet:
		return sourceConfigFile
	default:
		return sourceDefault
	}
}

type debugEntry struct {
	name   string
	value  string
	source configSource
}

func formatDebugConfig(entries []debugEntry, noColor bool) string {
	var b strings.Builder
	b.WriteString("Configuration:\n")
	for _, e := range entries {
		if noColor {
			fmt.Fprintf(&b, "  %-8s = %-40s [%s]\n", e.name, e.value, e.source.label())
		} else {
			fmt.Fprintf(&b, "  %-8s = %s%-40s [%s]%s\n", e.name, e.source.ansiColor(), e.value, e.source.label(), ansiReset)
		}
	}
	return b.String()
}

func flagProvided(args []string, name string) bool {
	long := "--" + name
	short := "-" + name
	for _, a := range args {
		if a == long || a == short || strings.HasPrefix(a, long+"=") || strings.HasPrefix(a, short+"=") {
			return true
		}
	}
	return false
}

// redactedPresence never returns the value itself, only whether it is set,
// so no information about it leaks into --debug output.
func redactedPresence(value string) string {
	if value == "" {
		return "<unset>"
	}
	return "<set>"
}

// printDebugConfig writes a human-readable summary of s's effective
// configuration and where each value came from to out. args is the raw
// command-line invocation, used to detect flags set explicitly on the
// command line; fileCfg is the configuration loaded from the config file;
// tokenEnvSet and apiURLSet report whether SCTS_TOKEN and SCTS_API_URL are
// set in the environment.
func printDebugConfig(out io.Writer, s *sctsCLI, args []string, fileCfg fileConfig, tokenEnvSet, apiURLSet bool) {
	_, configEnvSet := os.LookupEnv("SCTS_CONFIG")
	_, outputEnvSet := os.LookupEnv("SCTS_OUTPUT")
	_, timeoutEnvSet := os.LookupEnv("SCTS_TIMEOUT")

	entries := []debugEntry{
		{
			name:   "config",
			value:  s.configPath,
			source: classifySource(flagProvided(args, "config"), configEnvSet, false),
		},
		{
			name:   "output",
			value:  string(s.outputFormat),
			source: classifySource(flagProvided(args, "output"), outputEnvSet, false),
		},
		{
			name:   "timeout",
			value:  fmt.Sprintf("%d", s.timeout),
			source: classifySource(flagProvided(args, "timeout"), timeoutEnvSet, fileCfg.Timeout != nil),
		},
		{
			name:   "token",
			value:  redactedPresence(s.token),
			source: classifySource(false, tokenEnvSet, fileCfg.Auth.Token != ""),
		},
	}

	if apiURLSet {
		entries = append(entries, debugEntry{
			name:   "api-url",
			value:  redactedPresence(s.apiURL),
			source: sourceEnv,
		})
	}

	noColor := os.Getenv("NO_COLOR") != ""
	fmt.Fprint(out, formatDebugConfig(entries, noColor))
}
