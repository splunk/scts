## Routing and workflow decisions

- [README.md](./README.md): start here for the CLI purpose, installation, supported configuration and command reference; keep user-facing behavior consistent with it.
- [Makefile](./Makefile): use the existing lint, hook-installation and API-generation targets rather than introducing parallel tooling.
- [go.mod](./go.mod): use its Go version and module inputs as the source of truth for the supported host-based environment.
- [go.sum](./go.sum): preserve reproducible dependency resolution; dependency changes require `go mod tidy -diff` to report no diff.
- [cmd/scts](./cmd/scts): keep this as the executable entrypoint; put CLI command behavior in `internal/scts`.
- [internal/scts](./internal/scts): command behavior belongs here; prefer integration tests through `Run` to exercise observable CLI behavior.
- [internal/scts/scts_test.go](./internal/scts/scts_test.go): use the existing CLI harness and fixtures instead of requiring live API credentials or stacks for tests.
- [internal/scts/testdata](./internal/scts/testdata): golden fixtures belong under `<TestName>/<case>`; regenerate intentionally with `go test ./internal/scts -run <TestName> -update` and review output changes.
- [internal/textoutput](./internal/textoutput): human-readable formatting lives here; start its edit/test loop with `go test ./internal/textoutput`.
- [internal/sctsapi](./internal/sctsapi): `openapi.json` and `cfg.yml` are generator inputs; `gen.go` is generated output. Run `make generate-sctsapi`, never hand-edit `gen.go`, then run `go test ./...`. CI reruns `go generate ./...` and requires a clean diff.
- [internal/scts/config.go](./internal/scts/config.go): preserve timeout and token precedence when changing configuration; cover failure and recovery with Run-based integration tests.
- [CODEOWNERS](./CODEOWNERS): use the existing review owner for ownership questions rather than inventing a separate assignment system.
- [Pull request template](./.github/PULL_REQUEST_TEMPLATE.md): explain context, change type, approach and observable impact; reference the issue when applicable.
- [Bug report form](./.github/ISSUE_TEMPLATE/bug.yml): route regressions and unexpected behavior here, preserving version, reproduction, actual and expected behavior.
- [Feature request form](./.github/ISSUE_TEMPLATE/feature-request.yml): route new capabilities and larger changes here for discussion before implementation; use the proposal to state intended behavior and acceptance conditions.
- [Issue configuration](./.github/ISSUE_TEMPLATE/config.yml): blank issues remain supported; classify them as bug, feature, docs or maintenance in their description so maintainers can route work without a new label/bot system.
- [CI workflow](./.github/workflows/ci.yaml): this is the shared PR validation path; local validation does not prove that hosted checks passed or that branch protection enforces them.
- [Release workflow](./.github/workflows/release.yaml): use the existing packaging/publishing path; obtain maintainer compatibility review and passing CI for the exact commit before pushing a release tag.
- [Development skill](./.agents/skills/scts-cli-development/SKILL.md): follow its implementation boundaries for CLI behavior, generated code and observable compatibility.
- [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments): follow package/identifier/interface naming, MixedCaps and initialisms such as `ID` and `URL`; comments explain why.
- [Go testing conventions](https://pkg.go.dev/testing): use `TestXxx` in same-package `<file>_test.go` files and useful `Func(args) = got; want want` failure messages.

## Intentional repository choices

This CLI uses runtime environment variables and user-level configuration. `.env.example`, `.env.template` and repository-local secret files are unnecessary; do not add placeholders or secret-file ignore patterns solely for a checklist. `SCTS_TOKEN` overrides the saved token. Host-based development is supported; dev-container criteria do not apply unless the project adopts that workflow.
Keep this guidance in one file: its reasoning and safety instructions are useful during ordinary work. Prefer meaningful routes to existing sources over extra documents or links added only to increase a readiness routing percentage.
Issue descriptions and the existing forms carry work types; no separate labels, board, priority system or automatic assignment is required. Maintainers decide priority and ownership. Do not claim that a documented policy proves hosted enforcement.

## Validation and prerequisites

Use Go, Git and Make. Install the linter version selected by CI (`go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0`) and add `$(go env GOPATH)/bin` to `PATH`; API regeneration also needs curl and jq. Before committing, enable the tracked hook with `make install-hooks`.
Formatting-only changes require empty `gofmt -l .` output. CLI behavior changes require `go test ./internal/scts/...` and an added/extended Run-based integration test. Use `go test ./...` for generated-client, cross-package or broad changes, and `make lint` for broad or multi-package refactors.
For CI-speed evidence, inspect completed PR runs for the matching commit and compare job start/end times and outcomes across runs; do not infer hosted performance from a cached local test. If host access is unavailable, report the evidence gap instead of adding another CI system or claiming a pass.

## Credentials and mutation safety

Agents can handle bounded command/output changes, tests, docs and API regeneration. Resolve ambiguous API contracts, compatibility changes, security policy and release decisions with maintainers first. Live stack mutations and release publication need explicit task authorization.
Login writes config in place without locking: serialize writers. Interruption can leave invalid JSON; restore valid config or move the damaged file aside securely, then rerun login. Before deletion, verify the ID with `stack get`. Text mode prompts unless `--yes` is supplied; JSON mode does not prompt. Deletion has no local rollback.
To rotate a key, create a replacement at the Developer Program keys page, update `scts login` or injected `SCTS_TOKEN`, verify with `scts stack list`, then revoke the old key at the provider. Revoke exposed keys immediately; removing a local config does not revoke a key. Never include tokens in commits, issues or logs.
Do not commit files larger than 10 MiB; keep large assets outside Git with a reproducible download path. For a defective release, reinstall the previous known-good version and verify its checksum; publish a new patch rather than moving tags or replacing assets.
