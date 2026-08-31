package scts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLoadFileConfig(t *testing.T) {
	timeout30, timeout3600 := 30, 3600

	tests := []struct {
		name         string
		createFile   bool
		fileContent  string
		wantErr      string
		wantNotExist bool
		wantCfg      fileConfig
	}{
		{
			name:         "missing file",
			createFile:   false,
			wantNotExist: true,
		},
		{
			name:        "invalid JSON",
			createFile:  true,
			fileContent: "{not valid json",
			wantErr:     "parsing config file",
		},
		{
			name:        "negative timeout",
			createFile:  true,
			fileContent: `{"timeout": -1}`,
			wantErr:     "invalid timeout in config file",
		},
		{
			name:        "timeout above max",
			createFile:  true,
			fileContent: `{"timeout": 3601}`,
			wantErr:     "invalid timeout in config file",
		},
		{
			name:        "timeout at max is valid",
			createFile:  true,
			fileContent: `{"timeout": 3600}`,
			wantCfg:     fileConfig{Timeout: &timeout3600},
		},
		{
			name:        "valid config with token and timeout",
			createFile:  true,
			fileContent: `{"auth":{"token":"secret-token"},"timeout":30}`,
			wantCfg:     fileConfig{Auth: fileAuthConfig{Token: "secret-token"}, Timeout: &timeout30},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "scts.json")
			if tt.createFile {
				if err := os.WriteFile(path, []byte(tt.fileContent), 0o600); err != nil {
					t.Fatal(err)
				}
			}

			cfg, err := loadFileConfig(path)

			if tt.wantNotExist {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("loadFileConfig() error = %v; want errors.Is(err, os.ErrNotExist)", err)
				}
				return
			}

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("loadFileConfig() error = %v; want to contain %q", err, tt.wantErr)
				}
				return
			}

			if err != nil {
				t.Fatalf("loadFileConfig() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.wantCfg, cfg); diff != "" {
				t.Errorf("loadFileConfig() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
