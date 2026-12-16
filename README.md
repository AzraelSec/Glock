# Glock

<p align="center">
   <img alt="Glock Logo" src="/assets/logo.png" width="250">
</p>
<p align="center">
    <a href="https://github.com/AzraelSec/Glock/releases"><img src="https://img.shields.io/github/release/AzraelSec/Glock.svg" alt="Latest Release"></a>
    <!-- <a href="https://pkg.go.dev/github.com/AzraelSec/Glock?tab=doc"><img src="https://godoc.org/github.com/golang/gddo?status.svg" alt="GoDoc"></a> -->
    <a href="https://github.com/AzraelSec/Glock/actions"><img src="https://github.com/AzraelSec/Glock/actions/workflows/ci.yml/badge.svg" alt="Build Status"></a>
    <a href="https://coveralls.io/github/AzraelSec/Glock?branch=main"><img src="https://coveralls.io/repos/github/AzraelSec/Glock/badge.svg?branch=main" alt="Coverage Status" /></a>
</p>

Glock lets you manage multiple repositories and run development services
from one `glock.yml` file. You can use either capability on its own or both
together.

- **Manage repositories.** Clone libraries, documentation, or infrastructure
  repositories, check their Git status, and switch branches across them.
  None of the repositories needs a startup command.
- **Run a development stack.** Start an API and a web app together, wait for
  the API to accept requests before launching the app, and see both services’
  logs in one terminal.

> [!WARNING]
> Glock is under active development. Check the [release notes](https://github.com/AzraelSec/Glock/releases)
> for breaking changes before upgrading.

## Getting Started

1. Download the build for your operating system and architecture from
   [GitHub Releases](https://github.com/AzraelSec/Glock/releases).
2. Put the `glock` executable in a directory on your `PATH` and run
   `glock --help` to check the installation.

### Run your first stack

With Python 3 available as `python3` and ports 8000 and 8001 free, create
an empty directory and save this as `glock.yml` inside it.

```yaml
components:
  site:
    run: python3 -m http.server 8000 --bind 127.0.0.1
    readiness:
      http: http://127.0.0.1:8000/
  docs:
    run: python3 -m http.server 8001 --bind 127.0.0.1
    depends_on: [site]
```

From that directory, check the configuration and start both servers.

```sh
glock config validate
glock start
```

Glock waits for `site` to respond before starting `docs`. Open
[site](http://127.0.0.1:8000/) and [docs](http://127.0.0.1:8001/) to see
the same directory listing on both ports. Press Ctrl+C to stop the stack.

## Configuration

Put `glock.yml` in your project root. Glock finds it when you run a command
from that directory or a subdirectory.

- **Components** define the commands to run and which services they depend on.
- **Sources** point to Git checkouts or existing directories. Components without
  a source run from the project root, as in the example above.
- **Workspaces** group components so you can start part of a stack.
- **Tasks** are one-time commands that lifecycle hooks run during setup or cleanup.

Use the [annotated example](glock.example.yml) to adapt Glock to your project.
The [configuration reference](docs/configuration.md) covers individual fields,
readiness checks, and startup and shutdown order.

### Manage repositories without running services

If you only need Git operations, define `sources` and omit `components`.
For example, replace these URLs and branches with those of your repositories.

```yaml
sources:
  docs:
    type: github
    url: https://github.com/example/docs.git
    head: main
    path: docs
  infra:
    type: github
    url: https://github.com/example/infra.git
    head: main
    path: infra
```

Run `glock init local` to clone both repositories into `docs/` and `infra/`,
then `glock git status` to check both working trees.

### Configure Glock with an AI agent

To help an AI agent create or maintain a Glock configuration, install the
repository's [Glock skill](skills/glock/SKILL.md).

```bash
npx skills add AzraelSec/glock --skill glock
```

Try asking “Read our package scripts and Compose file, add the API and worker
to `glock.yml`, and validate the result without starting services.”

## Commands

- `glock init local` clones repositories listed in your local `glock.yml`.
- `glock init remote <url> [dir]` downloads a configuration and clones its repositories.
- `glock config validate` checks configuration values and references without starting services.
- `glock start` runs the full stack or selected components and their dependencies.
- `glock update` updates dependencies across project sources.
- `glock git status` groups repositories by local changes and upstream status.
- `glock git switch [branch]` switches repositories to a branch you supply or pick interactively.
- `glock git reset` restores configured branches or tags and pulls branch updates by default.
- `glock git tag` (alias `glock git yeet`) creates and pushes tags using `tag_pattern`.

Run `glock <command> --help` for options, for example `glock git tag --help`.

## License

Glock is released under the [MIT License](LICENSE). You are free to use, modify, and distribute this software in compliance with the terms of the license.
