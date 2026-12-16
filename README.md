# Glock - Simplify Multi-Repository Project Management

> Shooting flies with a bazooka

<p align="center">
   <img alt="Glock Logo" src="/assets/logo.png" width="250">
</p>
<p align="center">
    <a href="https://github.com/AzraelSec/Glock/releases"><img src="https://img.shields.io/github/release/AzraelSec/Glock.svg" alt="Latest Release"></a>
    <!-- <a href="https://pkg.go.dev/github.com/AzraelSec/Glock?tab=doc"><img src="https://godoc.org/github.com/golang/gddo?status.svg" alt="GoDoc"></a> -->
    <a href="https://github.com/AzraelSec/Glock/actions"><img src="https://github.com/AzraelSec/Glock/actions/workflows/ci.yml/badge.svg" alt="Build Status"></a>
    <a href="https://coveralls.io/github/AzraelSec/Glock?branch=main"><img src="https://coveralls.io/repos/github/AzraelSec/Glock/badge.svg?branch=main" alt="Coverage Status" /></a>
</p>

## Introduction

Welcome to Glock, the ultimate tool for managing your multi-repository projects with ease! Are you tired of juggling multiple repositories, versioning issues, and complex stacks? Look no further! Glock is here to simplify your development process and make it as effortless as shooting flies with a bazooka!

Glock is a powerful open-source project developed in Go, designed to assist teams in managing the development of their multi-repository projects. It offers a range of handy commands that streamline versioning, stack execution, and other useful operations. With Glock, you can bid farewell to those tedious manual tasks and embrace a smoother, more efficient workflow.

> [!WARNING]
> Please keep in mind that Glock is still under active development
> and therefore backward compatibility is not guaranteed and breaking changes are expected.

See [glock.example.yml](glock.example.yml) for an annotated configuration example.

## Key Features

- **Effortless Versioning:** Glock makes version management a breeze, allowing you to easily handle multiple repositories and their associated versions. Say goodbye to versioning conflicts and hello to seamless collaboration.

- **Streamlined Stack Execution:** With Glock, running your stack becomes a walk in the park, even if you're dealing with heterogeneous stacks. Its intuitive commands ensure that your projects operate smoothly and consistently across different environments.

- **All-in-One Solution:** Glock serves as your go-to tool, eliminating the need for countless small scripts to perform various development tasks. Say goodbye to fragmented workflows and welcome a unified solution for managing your multi-repository projects.

- **Open Source:** Glock is an open-source project, which means it's not only free to use but also encourages community contribution. You can enhance Glock's functionality, fix issues, or customize it to suit your unique requirements.

## Getting Started

To get started with Glock, follow these simple steps:

1. Clone the Glock repository to your local machine using the following command:

   ```bash
   git clone https://github.com/AzraelSec/glock.git
   ```

2. Change to the project directory:

   ```bash
   cd glock
   ```

3. Before using Glock, make sure you have Go installed on your system. You can download and install Go from the [official Go website](https://golang.org/dl/).

4. Build Glock by running the following command:

   ```bash
   make build
   ```

   This will compile the Glock binary.

## Configuration

A **project** is the set of sources, components, workspaces, and tasks defined
in one `glock.yml`. Put the file in your project root and run Glock from there
or from a subdirectory. Glock looks for `glock.yml` in the current directory,
then walks up to 20 parent directories, using the first match. Relative source
paths are resolved from the directory containing that file.

### How the pieces fit

A **source** provides files. A **component** defines a command to run, and a
**process** is one running instance of that command. A **workspace** groups
components. A **task** defines a one-shot command that a **lifecycle hook** runs
during setup or cleanup.

In the [example configuration](glock.example.yml), the `api` and `api-docs`
components both use the `backend` source and run from its Git checkout at
`backend/`. The `backend-focused` workspace groups those two components.

### `sources`

Each key in `sources` names a location that provides files. For example,
`backend` names a Git checkout at `backend/` and `tools` points to an existing
directory at `/opt/acme/tools`. Each source requires a `type` and a local `path`.

- `github` requires the repository `url` and a branch or tag in `head`. Use
  `glock init local` to clone the checkout.
- `filesystem` uses an existing directory. Its `path` can be absolute or
  relative to the project root.

Git source paths must name a subdirectory of the project root and contain
no `..` segments. Symlinks may resolve outside the project root. Set
`exclude_tag: true` on a Git source to leave it out of tagging and tag previews.

### `components`

Each key in `components` names a runnable unit, such as `api`, `SPA`, or
`local-proxy`. Its **execution directory** is the working directory for both
the main process and its lifecycle tasks.

- `run` is the required shell command. For example, `SPA` runs `pnpm run dev`.
- `source` is an optional key from `sources`. `SPA` uses `frontend` and runs
  from `frontend/`. Components without a source run from the project root.
- `env_filenames` lists optional dotenv files relative to the execution
  directory. Later files take precedence over earlier ones. Environment
  variables from the launching shell take precedence over all dotenv files.
- `on` defines optional lifecycle hooks for the component.
- `depends_on` names prerequisites that must start before this component's
  startup hooks run. `readiness` defines an optional startup check.

### Readiness and dependencies

Use `depends_on: [api]` to wait for `api` before running a component's startup
hooks. If `api` defines a readiness check, Glock waits for it to pass. Otherwise,
Glock waits for its startup hooks and process launch. A successful launch alone
can precede the service accepting requests.

Use a mapping for explicit conditions. `started` waits for launch even when
the prerequisite has a check. `ready` requires a configured check to pass.
`auto` uses the same behavior as the list form. All listed prerequisites must
satisfy their conditions. Config validation rejects unknown components, cycles,
and `ready` dependencies whose target has no check.

```yaml
components:
  api:
    run: ./scripts/start-api
    readiness:
      http: http://127.0.0.1:8000/readyz
      timeout: 30s
  web:
    run: pnpm run dev
    depends_on:
      api:
        condition: ready
```

Configure exactly one check per component. `http` sends a GET and accepts a 2xx
response without following redirects. `tcp` opens a connection to a `host:port`.
`exec` runs a shell command in the component's working directory with its
environment and passes on exit code zero. The first attempt runs after launch.
The overall `timeout` defaults to `30s`, `attempt_timeout` to `1s`, and `interval`
between attempts to `500ms`. Glock reruns checks on restart and stops probing
after the first success.

When a check times out or the process exits before passing it, Glock cleans up
that component and blocks downstream starts that still need it. Already running
components keep running. During full shutdown, dependent processes and their
cleanup hooks finish before their prerequisites are stopped.

### `workspaces`

Each workspace maps a name to a list of component keys. For example,
`backend-focused` groups `api` and `api-docs` for runtime operations. Use
lifecycle hooks for setup that must finish before a component starts.

### `tasks` and `on`

Declare each reusable task under the top-level `tasks` map. A task requires a
`run` command and accepts an optional `description`. In the example,
`build-assets` runs `pnpm run build`.

An `on` block refers to tasks by key. Place it at the top level to run hooks
from the project root around the whole stack, or under a component to run
hooks in that component's execution directory. Choose one form per block.

- `startup` and `shutdown` are separate lists of task keys. Glock awaits startup
  tasks in order and stops starting tasks on the first failure. It also attempts
  the shutdown tasks after startup fails.
- `steps` is a list of entries with a required `startup` task and an optional
  `cleanup` task. Glock registers each cleanup after its startup task succeeds
  and runs registered cleanups once in reverse order. A failed startup task is
  responsible for cleaning up its own partial work.

For example, `SPA` builds its assets before starting and registers
`clean-assets` after the build succeeds.

```yaml
components:
  SPA:
    source: frontend
    run: pnpm run dev
    on:
      steps:
        - startup: build-assets
          cleanup: clean-assets
```

### `tag_pattern`

This top-level Go template sets the tag name for Git sources and is required
for tagging. `.Now` is shared across repositories for the invocation, and
`.Branch` contains the selected ref for each repository. For example,
`'v{{ .Now.Format "20060102.150405" }}'` produces a timestamped tag.

### Upgrade an existing configuration

Back up your `glock.yml` before upgrading. For an older config with a top-level
`repos` section, move the repository definitions into `sources` and define the
commands you want to run under `components`. Use the
[configuration example](glock.example.yml) to check paths and lifecycle hooks.

If you adopted an earlier draft of this schema, remove the top-level `version`
field and rename source directory fields from `out` to `path`. The built-in
migration command has been removed. Validate the rewritten config before
starting the project. See [GitHub Releases](https://github.com/AzraelSec/Glock/releases)
for changes in each release.

If you populate a directory manually for an old `http` or `s3` source, keep
its source key and `path`, set `type: filesystem`, and remove `url`. Components
can keep referencing the same source key.

## Commands

The examples use `glock` on your PATH. From the Glock checkout after
`make build`, use `./glock` with the same arguments. Run `glock --help` for
the command list or `glock <command> --help` for a command's flags.

### Select sources

The `git` subcommands, `update`, `init local`, and `init remote` accept
`--sources` and `--exclude`. Use keys from the `sources` map. Repeat
either flag or pass comma-separated keys. Glock starts with all eligible
sources when `--sources` is omitted, then applies exclusions.

```sh
glock git status --sources backend,frontend
glock git switch main --exclude frontend --skip-dirty
glock update --sources backend --sources tools
```

Unknown keys are errors. An explicit `--sources` selection must be eligible
for the command. For example, a source with `exclude_tag: true` stays out of
tagging, and a filesystem source needs a supported updater to run an update.
An empty selection performs no work. Remote initialization validates the
selection against the downloaded config before writing it or cloning.

### Validate and run a stack

```sh
glock config validate
glock start
glock start --components api --components api-docs
glock start --workspaces backend-focused --workspaces only-frontend
```

`glock config validate` checks field values and references without starting
processes. With neither flag, `glock start` starts all components, including
sourceless ones. Repeat `--components` to select component keys, or repeat
`--workspaces` to select all members of those workspaces. When both flags are
present, `--components` takes priority and workspace selections are ignored.
Glock also starts transitive dependencies, including those from other sources.
For example, `--workspaces only-frontend` selects `SPA` and brings in `api`.
For stacks that use readiness or dependencies, `start` reports which components
passed a check and which started without one.

Glock labels output by component, cleans up failed components, and keeps healthy
ones running. When `start` ends, it exits nonzero if any component failed. If
output falls behind or a pipe cannot be fully drained, Glock reports the loss
on shutdown.

### Initialize repositories

- `glock init local` clones the Git sources from the resolved config.
- `glock init remote <url> [dir]` downloads the config into the target directory
  before cloning. After a partial failure, fix the reported error and run
  `glock init local` from that directory. Glock verifies the checkout root,
  origin URL, checked-out commit, and readable Git index before skipping an
  existing checkout.

### Work with Git sources

`glock git` operates on the Git sources defined in `glock.yml`.

- `glock git status` groups repositories by working-tree and upstream status.
- `glock git switch` opens a searchable branch picker and lets you review which
  repositories are eligible before switching. `glock git switch <branch>` switches
  directly. Use `--skip-dirty` to skip checkouts with local changes, or
  `--force` when you intend to allow switching dirty checkouts. These options
  are mutually exclusive.
- `glock git reset` returns checkouts to their configured branches or tags.
  It pulls branch changes by default. A tag checkout uses detached HEAD and
  skips pulling. If a branch and tag share a name, the local branch takes
  precedence. In an interactive terminal, a live table
  shows each source's current phase and the reason for any wait, skip, or failure.
  A dirty selected repository blocks reset by default. Add `--skip-dirty` to leave
  those repositories alone and continue with clean ones. Independent Git
  repositories reset in parallel. Sources with overlapping checkout paths or
  shared Git metadata reset in source-key order. Reset does not recurse into
  submodules. Configure and select a submodule as its own source to reset it.
- `glock git tag --preview` shows the planned tag, source ref, and destination.
  Pass `--current` to tag the current branch instead of the configured ref.
  Preview also accepts `--skip-push` and `--pre-pull=false`.

The top-level forms `glock status`, `glock switch`, `glock reset`, and
`glock tag` remain available for at least one release. `glock yeet` and
`glock git yeet` are aliases for tagging and display the existing banner
when creating tags.

### Update dependencies

`glock update` accepts `yarn`, `npm`, `pnpm`, `bundler`, `go mod`, and `cargo`
as source `updater` values. For Git sources, Glock uses a supported override
or infers the updater from dependency files. Set `_ignore_` to skip a source.
Filesystem sources opt in with a supported updater name. Omit the field, leave
it empty, or set `_ignore_` to skip a filesystem source. A filesystem-only
project can run updates without Git.

Use ↑/↓ to select a failure and Enter to expand it. Press `q` or Esc to close
the results once updates finish. Use `--disableTui` for plain output, or
`--disableTui --output` to print the updater output to stdout.

## License

Glock is released under the [MIT License](LICENSE). You are free to use, modify, and distribute this software in compliance with the terms of the license.
