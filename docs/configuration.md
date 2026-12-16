# Glock configuration reference

A **project** is the set of sources, components, workspaces, and tasks defined
in one `glock.yml`. Put the file in your project root and run Glock from there
or from a subdirectory. Glock looks for `glock.yml` in the current directory,
then walks up to 20 parent directories, using the first match. Relative source
paths are resolved from the directory containing that file.

## How the pieces fit

A **source** provides files. A **component** defines a command to run, and a
**process** is one running instance of that command. A **workspace** groups
components. A **task** defines a one-shot command that a **lifecycle hook** runs
during setup or cleanup.

In the [example configuration](../glock.example.yml), the `api` and `api-docs`
components both use the `backend` source and run from its Git checkout at
`backend/`. The `backend-focused` workspace groups those two components.

## `sources`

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

## `components`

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

## Readiness and dependencies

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

If you configure readiness, choose one check per component. `http` sends a GET and accepts a 2xx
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

## `workspaces`

Each workspace maps a name to a list of component keys. For example,
`backend-focused` groups `api` and `api-docs` for runtime operations. Use
lifecycle hooks for setup that must finish before a component starts.

## `tasks` and `on`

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

## `tag_pattern`

This top-level Go template sets the tag name for Git sources and is required
for tagging. `.Now` is shared across repositories for the invocation, and
`.Branch` contains the selected ref for each repository. For example,
`'v{{ .Now.Format "20060102.150405" }}'` produces a timestamped tag.
