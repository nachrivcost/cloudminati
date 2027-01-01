# Contributing

The project does not accept external contributions yet. Contributors will need to sign a CLA.

## Layout

| Path | Content |
|---|---|
| `cmd/cloudminati` | Server binary (roles `web`, `ingest`, `worker`). |
| `cmd/cloudminati-agent` | Agent binary. |
| `internal/core` | Provider-agnostic domain and the provider contract. |
| `internal/db` | Migrations (`migrations/`) and SQL queries for sqlc (`queries/`); generated code in `internal/store`. |
| `internal/api` | User REST API under `/api`. |
| `providers/` | One package per provider; `providers/all` is the distribution list. |
| `agent/` | Agent collector code. |
| `web/` | React + TypeScript + Vite SPA, embedded in the server binary. |
| `deploy/compose`, `deploy/helm`, `deploy/onboarding` | Docker Compose, Helm charts and account onboarding templates. |
| `docs/` | Operation, agent, migration and provider guides (Spanish). |

## Build

Requires Go (version in `go.mod`) and Node.js with npm.

```sh
make build   # bin/cloudminati, bin/cloudminati-agent and web/dist
make test
make check   # lint, govulncheck and license checks, as in CI
make generate  # regenerate internal/store from internal/db/queries (needs sqlc)
```

Integration tests start PostgreSQL with testcontainers and need a running Docker daemon. `internal/dbtest` gives each test its own migrated database, cloned from a template in one container per test binary.

## Conventions

- Go: `gofmt`, standard library first, no ORM (`pgx` + `sqlc`).
- Comments: only what the code does not say, one line.
- Commits: English, [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`, `chore:`…), short subject plus at most two or three lines. `feat` and `fix` subjects become the release notes.
- Dependencies: Apache-2.0, MIT, BSD or MPL-2.0 only. CI enforces it.
- Facts about AWS or GCP APIs, quotas or permissions must cite the official documentation.

## Versions

Versions follow [Semantic Versioning](https://semver.org/):

- **Patch** (`1.0.1`): only fixes.
- **Minor** (`1.1.0`): new features. Migrations run on upgrade without manual steps.
- **Major** (`2.0.0`): upgrading needs a change in the installation, such as a renamed variable or a removed API route. Those commits carry `!` (`feat!:`).

The maintainer pushes a `vX.Y.Z` tag on `main`, and CI builds, signs and publishes the images, the charts and the GitHub release.
