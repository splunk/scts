# SCTS

## Overview

SCTS CLI exposes [Splunk Cloud Testing Sandbox (SCTS) API](https://scts.dev.splunk.com/openapi.json)
functionalities as a Command Line Interface (CLI).

Sign in to [Developer Portal](https://dev.splunk.com/) to gain SCTS API access.

## Installation

```sh
go install github.com/splunk/scts/cmd/scts@latest
```

## Usage

### Authentication

#### Login command

Login user-wide with:

```sh
scts login
```

This command will ask you for SCTS token and will store it at `$XDG_CONFIG_HOME/scts/scts.json`.
From now on this will be the default token used for all SCTS stack management operations.

#### SCTS_TOKEN

`SCTS_TOKEN` environment variable can be used to override the default token.

```sh
SCTS_TOKEN="<token>" scts [<subcommand> ...]
```

### Stack management

#### List splunk versions

```sh
scts stack versions
```

#### Create stack

```sh
scts stack create                     # Create stack with latest stable Splunk version.
scts stack create --version <version> # Specify custom stack version
scts stack create --wait              # Wait till stack is in RUNNING state.
```

#### Delete stack

```sh
scts stack delete <id>
scts stack delete --wait <id> # Wait till stack is fully removed
```

#### List all stacks

```sh
scts stack list
```

#### Get stack by id

```sh
scts stack get <id>
```

### JSON output mode

The default output mode is text, which is for human use, for programmatic use of this CLI use `--output=json`:

```sh
scts [<subcommand> ...] --output=json
```

### More details

For more information see respective help pages:

```sh
scts [<subcommand> ...] --help
```

## Developing

```sh
go run ./cmd/scts --help   # Run SCTS CLI
go test ./...              # Run entire test suite
make generate-sctsapi      # Download latest openapi.json and regenerate the API client.
```

## Contributing

We welcome contributions! Before submitting code, please review the [Contributions to Splunk](https://www.splunk.com/en_us/form/contributions.html)
page - all contributors must sign Splunk's Contributor License Agreement (CLA).

### Issues and bug reports

If you encounter unexpected behavior, please [open an issue](https://github.com/splunk/scts/issues).

### Pull requests

We'd love to receive your pull requests! For bug fixes, feel free to open a PR directly. For new features
or larger changes, consider [opening a feature request issue](https://github.com/splunk/scts/issues) first
to discuss the idea and reach consensus with the team before investing time in implementation.

Before submitting, please make sure you have signed the [Splunk CLA](https://www.splunk.com/en_us/form/contributions.html).

