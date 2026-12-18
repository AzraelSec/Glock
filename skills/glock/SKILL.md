---
name: glock
description: Create, update, explain, or troubleshoot Glock glock.yml files from project manifests, development scripts, and Compose services. Use for Glock configuration validation, startup dependencies, workspaces, and lifecycle hooks.
---

# Glock

## Find the project

Locate the nearest `glock.yml` in the working directory or up to 20 parents.
Its directory is the project root. If creating a new project, establish the
intended root from the user's scope and project files before writing there.
Check that an ancestor config belongs to the requested project before editing.

Run Glock only from the directory containing the intended `glock.yml` or a
descendant where it is the nearest config. Always use directory discovery.
Never set or rely on a config path environment override. If an override is
active, use a clean shell without it.

## Derive the smallest useful change

1. Read the existing config and relevant development instructions. For an
   update, trace the affected keys and their callers. Keep comments, ordering,
   custom commands, and unrelated settings intact.
2. Check package scripts, lockfiles, Make targets, Compose services, and
   example environment files for the requested processes. Prefer documented
   development commands. Check whether a wrapper already starts other services
   before adding them separately. Ask only about choices the files leave open.
3. Use the bundled [JSON Schema](glock.schema.json) for exact keys, types, and
   required fields. Follow the relevant property into `$defs` (for example,
   `%23Component` means `#Component`). The config is unversioned. If the
   installed CLI disagrees, check its matching release documentation.

## Map files to Glock

- Run root commands as sourceless components. For an existing subdirectory,
  use a `filesystem` source with a project-relative or absolute path. Share a
  source across processes that use the same directory. Use `github` for a
  managed checkout with a verified URL, branch or tag (`head`), and relative
  path below the root without `..`. Git operations apply once per Git source.
- Resolve `run` and `env_filenames` from the component directory. Later dotenv
  files win, then host values take precedence. Reference files without copying
  credentials. Check that the command works from that directory.
- Use `depends_on: [api]` for automatic ordering. It waits for readiness when
  configured and process launch otherwise. Use `started` for launch only or
  `ready` to require a check. Verify the actual HTTP endpoint, TCP address,
  or exit-zero command before adding a probe.
- Put one-shot commands in `tasks`. Reference task keys in project or component
  hooks. Preserve existing startup and shutdown lists. For paired setup and
  teardown use `on.steps` alone. Successful steps register cleanup in reverse
  order.
- Group component keys in `workspaces`. Selecting a component or workspace
  includes transitive dependencies. On rename, update source references,
  dependency lists or maps, workspace members, and hook references as applicable.

For example, if the root package defines a worker script and the API under
`services/api` exposes the indicated endpoint, this workspace starts both.

```yaml
sources:
  backend:
    type: filesystem
    path: services/api
components:
  api:
    source: backend
    run: npm run dev
    readiness:
      http: http://127.0.0.1:8000/readyz
  worker:
    run: npm run worker
    depends_on: [api]
workspaces:
  jobs: [worker]
```

## Verify

For troubleshooting, reproduce the validation error before editing. After
changes, run `glock config validate` from the project root. Check unknown
references, dependency cycles, and missing checks on `ready` targets. Verify
local directories and scripts separately. Validation does not run services
or prove endpoints respond. Avoid starting services or changing checkouts
just to test a config.

If Glock is unavailable, check against the bundled schema with a Draft 2020-12
validator if available. Use a YAML 1.2 parser so `on` remains a string key.
Report which checks ran, any unresolved assumptions, and the effect on startup.
