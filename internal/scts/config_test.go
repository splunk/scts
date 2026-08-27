package scts

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFileConfigMissingFileDefaultPath(t *testing.T) {
	cfg, err := loadFileConfig(filepath.Join(t.TempDir(), "does-not-exist.json"), false, io.Discard)
	if err != nil {
		t.Fatalf("loadFileConfig() error = %v; want nil", err)
	}
	if cfg != (fileConfig{}) {
		t.Errorf("loadFileConfig() = %+v; want zero value", cfg)
	}
}

func TestLoadFileConfigMissingFileExplicitPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "does-not-exist.json")

	_, err := loadFileConfig(path, true, io.Discard)
	if err == nil {
		t.Fatal("loadFileConfig() error = nil; want error")
	}
}

func TestLoadFileConfigInvalidJSON(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte("{not valid json"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := loadFileConfig(path, false, io.Discard)
	if err == nil {
		t.Fatal("loadFileConfig() error = nil; want error")
	}
}

func TestLoadFileConfigNegativeTimeout(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{"timeout": -1}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := loadFileConfig(path, false, io.Discard)
	if err == nil {
		t.Fatal("loadFileConfig() error = nil; want error")
	}
}

func TestLoadFileConfigTimeoutAboveMax(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{"timeout": 3601}`), 0o600); err != nil {
		t.Fatal(err)
	}

	_, err := loadFileConfig(path, false, io.Discard)
	if err == nil {
		t.Fatal("loadFileConfig() error = nil; want error")
	}
}

func TestLoadFileConfigTimeoutAtMaxIsValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{"timeout": 3600}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadFileConfig(path, false, io.Discard)
	if err != nil {
		t.Fatalf("loadFileConfig() error = %v; want nil", err)
	}
	if cfg.Timeout == nil || *cfg.Timeout != 3600 {
		t.Errorf("cfg.Timeout = %v; want 3600", cfg.Timeout)
	}
}

func TestLoadFileConfigValid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{"auth":{"token":"secret-token"},"timeout":30}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := loadFileConfig(path, false, io.Discard)
	if err != nil {
		t.Fatalf("loadFileConfig() error = %v; want nil", err)
	}
	if cfg.Auth.Token != "secret-token" {
		t.Errorf("cfg.Auth.Token = %q; want %q", cfg.Auth.Token, "secret-token")
	}
	if cfg.Timeout == nil || *cfg.Timeout != 30 {
		t.Errorf("cfg.Timeout = %v; want 30", cfg.Timeout)
	}
}

func TestLoadFileConfigWarnsOnLoosePermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	var warn bytes.Buffer
	if _, err := loadFileConfig(path, false, &warn); err != nil {
		t.Fatalf("loadFileConfig() error = %v; want nil", err)
	}
	if !strings.Contains(warn.String(), "readable or writable by others") {
		t.Errorf("warn.String() = %q; want a loose-permissions warning", warn.String())
	}
}

func TestLoadFileConfigNoWarningOnStrictPermissions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "scts.json")
	if err := os.WriteFile(path, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var warn bytes.Buffer
	if _, err := loadFileConfig(path, false, &warn); err != nil {
		t.Fatalf("loadFileConfig() error = %v; want nil", err)
	}
	if warn.String() != "" {
		t.Errorf("warn.String() = %q; want no warning for 0600 permissions", warn.String())
	}
}

func TestResolveTimeout(t *testing.T) {
	fileValue := 45

	tests := []struct {
		name      string
		cliSet    bool
		cliValue  int
		fileValue *int
		want      int
	}{
		{name: "flag/env set wins over config file", cliSet: true, cliValue: 10, fileValue: &fileValue, want: 10},
		{name: "config file used when flag/env unset", cliSet: false, fileValue: &fileValue, want: 45},
		{name: "default when nothing set", cliSet: false, fileValue: nil, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveTimeout(tt.cliSet, tt.cliValue, tt.fileValue)
			if got != tt.want {
				t.Errorf("resolveTimeout() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestResolveToken(t *testing.T) {
	tests := []struct {
		name      string
		envSet    bool
		envValue  string
		fileValue string
		want      string
	}{
		{name: "env wins over config file", envSet: true, envValue: "env-token", fileValue: "file-token", want: "env-token"},
		{name: "config file used when env unset", envSet: false, fileValue: "file-token", want: "file-token"},
		{name: "empty when neither set", envSet: false, fileValue: "", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := resolveToken(tt.envSet, tt.envValue, tt.fileValue)
			if got != tt.want {
				t.Errorf("resolveToken() = %q; want %q", got, tt.want)
			}
		})
	}
}
