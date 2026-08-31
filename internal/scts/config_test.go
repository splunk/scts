package scts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

func TestLoadFileConfig(t *testing.T) {
	timeout30, timeout3600 := 30, 3600

	tests := []struct {
		name        string
		createFile  bool
		fileContent string
		explicit    bool
		wantErr     string
		wantCfg     fileConfig
	}{
		{
			name:       "missing file at default path is not an error",
			createFile: false,
			explicit:   false,
			wantCfg:    fileConfig{},
		},
		{
			name:       "missing file at explicit path is an error",
			createFile: false,
			explicit:   true,
			wantErr:    "config file not found",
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

			cfg, err := loadFileConfig(path, tt.explicit)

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
