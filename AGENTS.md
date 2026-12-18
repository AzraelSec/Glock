# AGENTS.md

## Entry Points
- CLI entrypoint is `cmd/cli/main.go`; it just calls `commands.ExecuteRoot()`.
- User-facing subcommands live under `cmd/cli/commands/`.
- Shared terminal rendering lives in `internal/ui`. Git and batch helpers are in
  `internal/git` and `internal/runner`.

## Verified Commands
- Build everything: `go build ./...`
- Build the shipped binary: `make build` or `go build -o glock cmd/cli/main.go`
- Run the CLI locally: `go run ./cmd/cli --help`
- Single package test: `go test ./internal/config`
- Single test: `go test ./internal/config -run TestRepositoryCatalog`
- Static analysis: `go tool staticcheck ./...`
- CUE tooling: `go tool cue`

## Verification Baseline
- CI runs `go fix ./...` and checks for a clean diff, then runs
  `go build -v ./...` and `go test -v -race -covermode atomic -coverprofile=covprofile ./...`.

## Config Resolution

- After changing `#Config` or its definitions, regenerate the skill's schema from the repository root with
  `go tool cue def -e '#Config' --out jsonschema -f -o skills/glock/glock.schema.json internal/config/schema.cue`.
  Review `skills/glock/SKILL.md` separately for changes to runtime behavior or reference validation.
- Config filename is hardcoded to `glock.yml`.
- Config discovery is: `GLOCK_CONFIG_PATH` if set, otherwise search upward from cwd for the nearest `glock.yml`, up to 20 parent directories.
- CUE validates local and remote configs against `#Config` in
  `internal/config/schema.cue`. The schema is unversioned and uses `sources`
  and `components`.
- Update `glock.example.yml` and its comments in the same change whenever
  config fields, defaults, validation rules, or runtime behavior make the example
  incomplete or inaccurate. Validate it with
  `GLOCK_CONFIG_PATH="$PWD/glock.example.yml" go run ./cmd/cli config validate`
  and `go test ./internal/config -run TestParseConfig_ValidExample`.
- The config directory is the project root; every source requires `path`. Remote paths are relative to the root; filesystem paths may be absolute or relative and refer to an existing directory. Git paths cannot lexically be the root; symlinks can resolve outside it.
- Git commands operate once per `github` source. The `head` field gives the
  configured branch or tag.
- `glock config validate` runs the real CUE and reference-validation pipeline without starting processes.

## Runtime and Lifecycle
- `start` uses engine sessions, awaited hooks, and component dotenv files; host environment values win.
- Repeat `start --components` for component keys or `start --workspaces` for
  workspace names. When both flags are set, component selection takes priority.
  Glock includes transitive dependencies from any source.
- No filter starts all components, including sourceless services. Glock cleans up failed components while healthy ones keep running.
- Existing startup/shutdown lists retain their behavior; `on.steps` pairs successful startup tasks with reverse-order cleanup.
- Live output queues and snapshot history are bounded and report output loss; environment values are excluded from frontend snapshots.

## Git Commands
- `glock git status` groups repositories by working-tree and upstream status.
- `glock git switch` opens a searchable branch picker and shows an impact review before
  switching. `glock git switch <branch>` runs directly. `--force` allows dirty
  checkouts.
- `glock git reset --exclude` filters Git source keys before checking working trees.
  By default, a dirty selected repo stops the reset before any checkout.
  `glock git reset --skip-dirty` skips switching and pulling dirty repos and resets the
  clean ones. Tag-pinned sources are checked out in detached HEAD and skip the
  pull.
- `glock git tag` requires `tag_pattern`. Glock skips repos with `exclude_tag: true`.
- `glock git tag --preview` resolves the per-repo tag plan using read-only local checks.
  `glock git tag --skip-push` creates local tags.
  Push mode requires exactly one remote per repository.

## Update Command
- `update` is TUI-first by default.
- In a terminal, completed updates with failures stay open for inspection.
  Use the arrow keys to select a failure and Enter to expand it.
- For scripting/debugging, use `glock update --disableTui`; `--output` only works together with `--disableTui`.
- Updater inference is lockfile-based in this order: `yarn.lock`, `package-lock.json`, `pnpm-lock.yaml`, `Gemfile.lock`/`Gemfile`, `go.mod`, `Cargo.lock`/`Cargo.toml`.
- Per-Git-source `updater` can force a backend; `_ignore_` skips updates for that repo.

## Init Command
- `glock init local` clones repos from the resolved local `glock.yml`.
- `glock init remote <url> [dir]` downloads the remote config into `<dir>/glock.yml` before cloning.
- After a partial init, fix the reported error and rerun `glock init local`
  with the downloaded config. Existing checkouts must pass verification before
  init skips them.

## Architecture

- Engine sessions and stack execution live in `internal/engine`. The frontend
  contract lives in `internal/runtime/protocol.go`, with a client in `internal/frontend`.
- Lifecycle ordering and cleanup live in `internal/orchestrator`. Process
  management and output draining live in `internal/process`.

## Releases

- The release target runs from `main` and uses GoReleaser. Publish
  release-specific notes in the matching GitHub release description.
- For the first release with the unversioned configuration schema, include the
  following upgrade steps in the release notes. Back up `glock.yml` and move
  `repos` to `sources`. Set `type: github` and rename `remote` to `url`.
  Set `head` to the old `main_stream`, falling back to `root_main_stream`
  and then `main`. Replace `rel_path` with `path` relative to the directory
  containing `glock.yml`. Account for the old `root_path` and use the repository
  key when `rel_path` was omitted. Move runnable commands from `repos` and
  `services` into `components`. Run `glock config validate` before starting
  the project.
