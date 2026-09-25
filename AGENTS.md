Refer to [README.md](./README.md) for project overview and usage.

- Prefer integration tests, that call the scts CLI directly via the `internal/scts.Run` function,
  that test observable behaviour of the CLI, rather than testing internal methods.
- Comments explain "why", not "what".
