package scts

import (
	"fmt"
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

// redactedToken never returns the token value itself, or even its length —
// only a fixed-length mask so no information about the secret leaks.
func redactedToken(token string) string {
	if token == "" {
		return "<unset>"
	}
	return "**********"
}

func placeholderIfEmpty(value string) string {
	if value == "" {
		return "<unset>"
	}
	return value
}
