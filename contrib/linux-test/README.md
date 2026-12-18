# contrib/linux-test

Runs `go test` for a package pattern at a commit inside an Ubuntu 24.04
container approximating CI's Linux runner.

```sh
contrib/linux-test/run <commit> <package pattern> [go test flags...]

contrib/linux-test/run HEAD ./contrib/demo-line
contrib/linux-test/run main ./internal/version -v -count=1
YARDR_TEST_RPC=1 contrib/linux-test/run HEAD ./internal/store -race
```

## How it matches CI

The image (`contrib/linux-test/Dockerfile`, tagged
`yardr-linux-test:<go version>-<12-character Dockerfile sha256>`) starts from
`ubuntu:24.04`, installs standard runner packages (`golang-go`, `git`,
`ca-certificates`, `jq`, `curl`, `file`, `gcc`, `libc6-dev`), and unpacks Go
from `go.dev` at the version `<commit>:go.mod`
names into `/usr/local/go` first on `PATH` with `GOTOOLCHAIN=local`. Apt's older
`/usr/bin/go` stays installed behind it, as on CI's runner. It runs as the
non-root `ubuntu` user with no yardr-specific tools.

`run` exports `<commit>` with `git archive` into a temporary directory (a
worktree's `.git` points to host paths outside the container), initializes a
self-contained git repository there for tests that call `git ls-files`, mounts
it read-write at `/src`, and keeps `GOMODCACHE` and `GOCACHE` in two named
Docker volumes (`yardr-linux-test-gomod`, `yardr-linux-test-gocache`). It prints
the commit, image, container `go version`, and `/usr/bin/go version` before
running `go test`, and forwards `YARDR_TEST_RPC` when set. If Docker is missing
or not running, it prints one line to stderr and exits 2. Changing `Dockerfile`
changes the image tag, so the image rebuilds automatically.

## What it does not do

- **amd64 on arm64 hosts**: the container uses the host's architecture (`arm64`
  on Apple Silicon Macs, not CI's `amd64`). To test `linux/amd64` under
  emulation manually (slow), build and run the Dockerfile with
  `--platform linux/amd64`, for example
  `docker build --platform linux/amd64 --build-arg GO_VERSION=1.27.5 -t yardr-linux-test-amd64 contrib/linux-test`
  and `docker run --rm --platform linux/amd64 ...`.
- **herdr or other extra tools**: only Go and the base Ubuntu packages are
  installed; tests that need `herdr` skip, as they do on CI.
- **`.yardr/test`**: only `go test` runs, not the full depot gate script.

`go test ./contrib/linux-test` checks the missing/stopped-Docker exit-2 paths
on every machine, and runs `contrib/linux-test/run HEAD ./internal/version`
when `docker info` succeeds (skipping otherwise).
