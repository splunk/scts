## Summary

Implements shared configuration and authentication loading for all SCTS CLI commands. Precedence for every setting: **flag > env var > config file > default**. This change only *loads* configuration — creating a config file is deferred to the `login` command (separate task).

## Commands

| Command | Description | Auth required | Result |
|---|---|---|---|
| `scts login` | No-op placeholder (reserved for future interactive auth / config-file creation) | No | Exit 0, no output |

Any authenticated command (`stack ...`) run without a resolved token fails before doing anything:
```
$ scts stack list
no access token configured; set SCTS_TOKEN or run `scts login`
exit=1
```

## Global flags / settings

| Setting | Flag | Env var | Config file field | Default | Notes |
|---|---|---|---|---|---|
| Config path | `--config <path>` | `SCTS_CONFIG` | — | `<user-config-dir>/scts/scts.json` | If set explicitly (flag or env) and the file doesn't exist, **fails**: `config file not found: <path>`. If left at the default and the file doesn't exist, **not an error** — proceeds with defaults. |
| Request timeout | `--timeout <seconds>` | `SCTS_TIMEOUT` | `timeout` (int, seconds) | `0` (no timeout) | Valid range `0`–`3600`. Out-of-range from any source fails: flag/env → `invalid timeout: <n>: must be between 0 and 3600`; config file → `invalid timeout in config file <path>: <n>: must be between 0 and 3600`. |
| Access token | — (no flag) | `SCTS_TOKEN` | `auth.token` (string) | none | Never printed anywhere, in any error or output path. Missing token only matters for authenticated commands (`stack ...`); `login` doesn't need one. |
| API URL | — (no flag) | `SCTS_API_URL` | — | none | Read into `sctsCLI.apiURL` but currently unused (no flag/config-file equivalent yet, dev-only env override reserved for future HTTP client wiring). |

## Config file

- Location: `<user-config-dir>/scts/scts.json` (`os.UserConfigDir()` — e.g. `~/Library/Application Support/scts/scts.json` on macOS, `~/.config/scts/scts.json` on Linux), overridable via `--config`/`SCTS_CONFIG`.
- Schema:
  ```json
  {
    "auth": { "token": "..." },
    "timeout": 30
  }
  ```
- Malformed JSON fails: `parsing config file <path>: <json error>`.
- The file is **not** created automatically by this change — `scts login` (future task) will own that.

## Precedence examples

| Scenario | Flag | Env | Config file | Result |
|---|---|---|---|---|
| Nothing set | — | — | — | `timeout=0`, `token=""` (defaults) |
| Config file only | — | — | `timeout=30`, `auth.token=X` | `timeout=30`, `token=X` |
| Env overrides config file | — | `SCTS_TOKEN=Y`, `SCTS_TIMEOUT=60` | `timeout=30`, `auth.token=X` | `timeout=60`, `token=Y` |
| Flag overrides env and config file | `--timeout 15` | `SCTS_TIMEOUT=60` | `timeout=30` | `timeout=15` (token still resolved independently, from env/config since there's no `--token` flag) |

## Testing

- `internal/scts/config_test.go`: table-driven `TestLoadFileConfig` covering missing file (default vs. explicit path), invalid JSON, timeout validation (negative, above max, at max), and a fully valid file.
- `internal/scts/scts_test.go`: integration tests via `Run()` covering token/timeout precedence, missing/malformed config file behavior at both default and explicit paths, timeout bound enforcement from both flag and config file, and a guarantee that the token value never leaks into stdout/stderr under any failure path.
- Golden `testdata/TestCaptureOutput/*` files updated for the new `--timeout` flag in help text.
