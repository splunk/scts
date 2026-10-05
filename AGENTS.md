Refer to [README.md](./README.md) for project overview and usage.


- Prefer integration tests, that call the scts CLI directly via the `internal/scts.Run` function,
  that test observable behaviour of the CLI, rather than testing internal methods.
- Comments explain "why", not "what".
- Before commiting, enable the tracked pre-commit hook with `make install-hooks`.
 

## Intentional repository choices

- The absence of `.env.example` and `.env.template` is intentional: this CLI uses runtime environment variables and user-level configuration, so a repository-provided env file is not required. Don’t add a placeholder solely to satisfy a generic checklist.
