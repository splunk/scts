## Routing
- [README.md](./README.md): project overview, installation, and the full `scts` command reference.
- [Makefile](./Makefile): `make lint` runs golangci-lint; `make install-hooks` wires the pre-commit hook; `make generate-sctsapi` regenerates the API client.
- [internal/scts](./internal/scts): CLI entrypoint `Run`, exercised by `*_test.go` integration tests in the same package.
- [internal/sctsapi](./internal/sctsapi): generated SCTS API client; regenerate via `make generate-sctsapi`, do not hand-edit `gen.go`.
- [internal/textoutput](./internal/textoutput): human-readable output formatting used by `internal/scts`.
- [CODEOWNERS](./CODEOWNERS): default review owner for repository changes.
- [Pull request template](./.github/PULL_REQUEST_TEMPLATE.md): PR summary and issue-reference expectations.
- [CI workflow](./.github/workflows/ci.yaml): checks that run for pull requests.


## Intentional repository choices
- The absence of `.env.example` and `.env.template` is intentional: this CLI uses runtime environment variables and user-level configuration, so a repository-provided env file is not required. Don’t add a placeholder solely to satisfy a generic checklist.
- The supported credential paths are `SCTS_TOKEN` and user-level configuration; repository-local secret files are not part of the normal workflow. Don’t add secret-file patterns to `.gitignore` solely to satisfy a generic checklist.
- Readiness assessments: Don’t recommend or add Docker/devcontainer solely to satisfy a score. This CLI’s supported setup is host-based and does not claim to provide a containerized development environment; treat a dev-container criterion as not applicable unless the project adopts one as part of its supported workflow.


## Do's
- Prefer integration tests, that call the scts CLI directly via the `internal/scts.Run` function,
  that test observable behaviour of the CLI, rather than testing internal methods.
- Comments explain "why", not "what".
- Before commiting, enable the tracked pre-commit hook with `make install-hooks`.
- Naming follows [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) for packages, identifiers (MixedCaps, initialisms like `ID`/`URL`), and interfaces.
- Tests follow [`testing`](https://pkg.go.dev/testing) naming (`TestXxx` in `<file>_test.go`, same package) and [Useful Test Failures](https://go.dev/wiki/CodeReviewComments#useful-test-failures) messages (`Func(args) = got; want want`); golden files live in `testdata/<TestName>/<case>`, regenerated with `go test ./internal/scts -run <TestName> -update`.
- Formatting-only change: `gofmt -l .` must report nothing.
- Dependency or `go.mod`/`go.sum` change: `go mod tidy -diff` must report no diff.
- Behavior change to a CLI command or `internal/scts`: run `go test ./internal/scts/...`, adding or extending an integration test in `internal/scts/*_test.go` that calls `internal/scts.Run`.
- Change to the generated client in `internal/sctsapi`: regenerate with `make generate-sctsapi`, then run `go test ./...`.
- Focused local loop: start with `go test ./internal/scts/...` for CLI behavior changes or `go test ./internal/textoutput` for output formatting. Use `go test ./...` for generated-client, cross-package, or broad changes; run `make lint` for broad or multi-package refactors.
