# tsx-history — AGENTS.md

## Architecture

Go 1.25 gRPC service that syncs TSX trade data from two sibling local modules:
- `tsx-tracker` (gRPC :50051) — feeds tracker address via `TRACKER_ADDR`
- `tsx-evaluator` (gRPC :50052) — feeds evaluator address via `EVALUATOR_ADDR`

Package layout:
- `cmd/server/main.go` — entrypoint
- `internal/config/` — env-driven config loading with validation, fallback defaults
- `internal/db/` — PostgreSQL repository layer (jackc/pgx)
- `internal/grpcserver/` — gRPC server implementation
- `internal/syncer/` — sync logic between tracker/evaluator and local history DB
- `proto/tsx/v1/history.proto` — protobuf source; codegen output → `gen/`
- `deploy/quadlet/` — rootless quadlet files for podman/systemd

Replace directives in `go.mod` point to `../tsx-evaluator` and `../tsx-tracker`. All three repos are siblings in the workspace.

## Commands

```
make proto          # generate protobuf/gRPC stubs (buf)
make build          # proto + compile → bin/server
make run            # run locally (dev path)
go test ./...       # run all tests (no fixture services needed)
```

Tests rely on config defaults that assume a local PostgreSQL instance for integration; unit tests pass with env overrides only.

## Run stack locally

```
make docker-up   # postgres + tsx-tracker + tsx-evaluator + tsx-history via compose
make docker-down -v  # tear down and delete volumes
```

Each microservice requires `DB_HOST`, `DB_PORT`, `DB_USER`, `DB_PASSWORD`, `DB_NAME`, `DB_SSLMODE` env vars (defaults in `internal/config/`). `tsx-history` additionally needs `TRACKER_ADDR` and `EVALUATOR_ADDR`.

## Deploy with podman (rootless quadlet)

```
make quadlet-install   # copy .container/.env files, daemon-reload
make quadlet-enable    # build image + start tsx-history.service
```

Requires a `.env.podman` in `~/.config/tsx-history/` for secrets.

## Proto generation (without buf)

```
make proto-protoc  # direct protoc invocation (uses install'd protoc-gen-go and protoc-gen-go-grpc)
```

## Beginning Tasks
Before you begin a task, follow these steps:
1. Make sure all existing changes have been checked in; if there are existing changes, check them in.
2. Do a git fetch so that you have all of the latest changes.
3. Switch to a branch or create a branch appropriate for the changes that you will make

## Finishing Tasks
Once you complete any changes, additions, deletions, or modifications, follow these steps:
1. Check the code into a branch using git
2. Push the code to GitHub
3. Open a Pull Request for the changes you just pushed
4. Add me (bbwheeler) as a reviewer on the Pull Request

Your GitHub credentials can be found in the parent directory (../github.md)