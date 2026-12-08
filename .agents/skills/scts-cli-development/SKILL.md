---
name: scts-cli-development
description: Work on the SCTS Go CLI, its API client, command behavior, and tests.
---

# SCTS CLI development

Use this guide for changes to the SCTS CLI repository.

## Repository boundaries

- `cmd/scts` is the executable entrypoint; command behavior belongs in `internal/scts`.
- `internal/textoutput` owns human-readable output formatting.
- `internal/sctsapi` is generated from `openapi.json` and `cfg.yml`. Never hand-edit `gen.go`; update the source inputs and run `go generate ./internal/sctsapi`.
- Keep command behavior and API interactions testable without live SCTS credentials or stacks. Use the CLI `Run` entrypoint and mocked HTTP servers for integration tests.
- Preserve observable CLI behavior such as argument errors, output format, exit codes, and token/config precedence when refactoring.

## Change workflow

1. Read the relevant package and existing integration tests before editing.
2. For command behavior changes, add or update an integration test in `internal/scts` that calls `Run`.
3. Format Go changes with `gofmt` and run the repository checks described in `AGENTS.md` and `README.md` for the changed scope.
4. When changing API definitions or generator configuration, regenerate the client and review the resulting diff.

## Tooling

- `make lint` runs the configured linter; CI also checks formatting, module tidiness, generated API output, tests, and coverage.
- Follow `AGENTS.md` for ownership, review, and repository-specific conventions.
