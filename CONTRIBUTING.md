# Contributing to GoTTP

This document covers setting up a development environment, running the tests, and the conventions the repository follows.

## Prerequisites

- **Go**: the version in `go.mod` (Go 1.24 or later). CI uses `go-version-file: go.mod`.
- **Python 3.12** with the pinned Python TTP, for the comparison tests and the Python differential tests. CI uses Python 3.12.

## Getting Started

1. **Clone the repository**

   ```bash
   git clone https://github.com/roc-ops/gottp.git
   cd gottp
   ```

2. **Install the Go dependencies**

   ```bash
   go mod download
   ```

3. **Set up Python TTP** in a virtualenv. The version is pinned (`ttp==0.10.1`, `pyyaml==6.0.3`); the comparison suite fails on any other version.

   ```bash
   python3.12 -m venv .venv-ttp
   .venv-ttp/bin/pip install -r test/comparison/requirements.txt
   export GOTTP_PYTHON="$PWD/.venv-ttp/bin/python"
   ```

## Project Structure

- `gottp.go`, `doc.go`, ...: the public API (package `gottp`).
- `api/python/`: the Python-style API behind `NewParser`.
- `parser/`, `library/`, `guard/`: the engine for self-validating parsers, parser libraries and the sample guard (see [docs/PARSER_LIBRARY.md](docs/PARSER_LIBRARY.md)). Their JSON Schemas are in `parser/schemas/`, `library/schemas/` and `guard/schemas/`.
- `cmd/gottp/`: the `gottp` command, a nested module on Go 1.25.
- `internal/`: the parser, compiler, runtime, pattern engine, functions, macros, formatters and YANG validation.
- `test/`: integration tests, and the behaviour tests of the root package's exported API (the root keeps only the few test files that need its unexported identifiers; see [test/README.md](test/README.md)). `test/comparison/` compares GoTTP with Python TTP; `test/ttpsuite/` replays TTP 0.10.1's own test suite and the gottp issue repros.
- `examples/`: runnable example programs.
- `editor/`: the browser editor (WebAssembly).
- `docs/`: the user and migration guides (Markdown) and the reference documentation (Sphinx, `docs/source/`).
- `ttp-original/`: (optional) a clone of Python TTP, for reading its source.

`GLOSSARY.md` defines the terms used in code and issues. `AGENTS.md` describes the issue tracker and labels.

## Running Tests

### All Tests

```bash
GOTTP_PYTHON=/path/to/.venv-ttp/bin/python GOWORK=off go test ./...
```

`GOWORK=off` tests the root module alone, on its own Go version, as CI's root jobs do. Without it, the root `go.work` (the root and `cmd/gottp`) makes `./...` cover the `gottp` command too, which needs Go 1.25.

Without Python TTP 0.10.1, `test/comparison` **fails**; it doesn't skip. To skip it on purpose, set `GOTTP_SKIP_PYTHON_TTP=1`. The differential tests in `internal/pyre`, `internal/pymethod` and others compare with Python 3.12 and skip when `GOTTP_PYTHON` isn't set.

CI also runs `go vet ./...`, `go test -race`, staticcheck and `GOOS=js GOARCH=wasm go build ./...`.

The scaling tests (`Test…ScalesLinearly…`, `Test…ScaleLinearly`) are slow under `-race`: in `test/` they take about 8 to 10 minutes on their own, and the whole package can go past Go's 10-minute default timeout on a busy machine. Give the race run a longer timeout, as CI does (`-timeout 20m`), or skip the scaling tests with `-short`:

```bash
GOTTP_PYTHON=/path/to/.venv-ttp/bin/python GOWORK=off go test -race -count=1 -timeout 30m ./test/
GOTTP_PYTHON=/path/to/.venv-ttp/bin/python GOWORK=off go test -race -short ./test/
```

### The gottp command

`cmd/gottp` is its own module on Go 1.25. Test it from its folder (with an older Go, `GOTOOLCHAIN=auto` downloads 1.25):

```bash
cd cmd/gottp && go test -race ./...
```

Its `go.mod` requires the gottp release it ships with (`github.com/roc-ops/gottp vX.Y.Z`, with no `replace`, so that `go install github.com/roc-ops/gottp/cmd/gottp@vX.Y.Z` works). The root `go.work` uses the root and `cmd/gottp` and replaces that version with the working tree, so local builds, tests and CI build the command against the engine in the checkout; with `GOWORK=off` it would need the published release. `editor/wasm` isn't in the workspace: it keeps its `replace`, and the editor's Makefile sets `GOWORK=off`.

A gottp built from a checkout is a development build: `gottp version` says `(devel)`, and `gottp approve` and `gottp stamp` refuse to write a stamp (`--dry-run` still works), since `(devel)` names no engine. To approve or stamp with a build from source, set the version the CLI reads, `github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version`, with `-ldflags`, from the repository root:

```bash
go build -C cmd/gottp -ldflags "-X github.com/roc-ops/gottp/cmd/gottp/internal/cli.Version=v0.5.0" -o gottp .
./cmd/gottp/gottp version   # gottp v0.5.0 (go1.25.x)
```

Use the version of the release the checkout is at: the stamp tells everyone which engine vouched for a parser.

### The editor

`editor/wasm` is its own module too. Its WebAssembly bridge to the engine (`editor/wasm/bridge`) has no `syscall/js`, so its tests run on the host; the editor's library stores and safe-DOM helpers have Node tests (Node 22, no npm packages):

```bash
# editor/wasm isn't in the root go.work: GOWORK=off
(cd editor/wasm && GOWORK=off go test -race ./bridge/... && GOWORK=off GOOS=js GOARCH=wasm go vet ./...)
node --test editor/test/*.test.js   # from the repo root
```

`editor/gottp.wasm` and `editor/wasm_exec.js` are build products, not committed (#425): CI and the Pages deploy build them. Locally, `make -C editor build` builds both (the wasm with a pinned toolchain, `-trimpath` and `-ldflags="-s -w"`, reproducible); after changing the engine or the bridge, or pulling changes to them, rebuild the wasm with `make -C editor wasm`: a local `gottp.wasm` is not rebuilt for you and the Node tests would run against the old one. Without them, the editor page says how to build them.

The heuristic's timing tests (`generate-construction.test.js`, `generate-tables.test.js`) bound its time loosely by default (10 to 30 s), to catch a hang without failing on a slow, shared CI runner. For a tighter local check that also catches a slowdown, set `GOTTP_HEURISTIC_LARGE_MS` to a bound in milliseconds for each of those tests:

```bash
GOTTP_HEURISTIC_LARGE_MS=5000 node --test editor/test/*.test.js
```

Some Node tests (`editor/test/library-steps.test.js` and others through `editor/test/engine.js`) load `editor/gottp.wasm` and run the real engine, with `wasm_exec.js` from the Go toolchain the Makefile pins (`go env GOROOT` under that `GOTOOLCHAIN`). Without the wasm or without Go they are skipped and say why (with `CI` set, a missing wasm fails them instead). Rebuild the wasm before running them after an engine or bridge change.

A `gottp.wasm` built without `GOTTP_VERSION` is a development build: like a development `gottp`, its editor shows an approval's diff but refuses to approve, since a stamp must name a real version. To approve in the editor, build one with a version (the Pages deploy does this with the release tag on the commit it deploys):

```bash
make -C editor wasm GOTTP_VERSION=v0.5.0
```

### Releasing

A release is two tags on the same commit of `main`: `vX.Y.Z` (the root module) and `cmd/gottp/vX.Y.Z` (the command's module).

1. In a pull request: in `cmd/gottp/go.mod`, require `github.com/roc-ops/gottp vX.Y.Z`, and change the version in the root `go.work`'s `replace` to match; turn `## [Unreleased]` into `## [vX.Y.Z] - <date>` in `CHANGELOG.md` (the release notes are that section). The section must have a `### Library format` heading, saying "No change." when nothing changed (ADR 0008).
2. `cmd/gottp/go.sum` must hold the hash of the root module as tagged. The root module's zip leaves out `cmd/gottp`, so the hash can be computed before tagging, but it covers every other file: any commit to the root module changes it. On the commit to tag, run `.github/scripts/release-sum.sh vX.Y.Z`: it tags a local clone, checks the hash and runs `go install github.com/roc-ops/gottp/cmd/gottp@vX.Y.Z` against it. If the hash is stale, `--fix` (on a branch checked out at that commit) updates `cmd/gottp/go.sum`; merge that change through a pull request (it doesn't change the root module's hash) and run the script again on the merge commit.
3. Tag the commit the script passed, with annotated tags, and push both at once: `git push --atomic origin cmd/gottp/vX.Y.Z vX.Y.Z`. The root tag runs `.github/workflows/release.yml` (binaries for Linux, macOS and Windows on amd64 and arm64, `SHA256SUMS`, the GitHub release, titled from the tag message's first line, with a signed build provenance attestation for each archive and `SHA256SUMS`) and the Pages deploy; `cmd/gottp/vX.Y.Z` runs neither. The binaries are built with the latest Go 1.26 patch release (Go 1.25 gets no more security fixes), the Go version `.github/workflows/govulncheck.yml` checks the standard library at.

The release workflow runs as a dry run (archives as a workflow artifact, no release, read-only) by hand or on a pull request that changes it, the script, `go.work` or `cmd/gottp/go.mod`/`go.sum`. A dry run checks `go install` (step 2) only for a version not yet tagged: after a release, its default version (the one `cmd/gottp/go.mod` requires) is tagged, and the check is skipped with a notice; a release pull request's new version is checked in full.

### Security checks

- `.github/workflows/govulncheck.yml` runs [govulncheck](https://go.dev/doc/security/vuln/) on the root module and `cmd/gottp` on each pull request, on `main` and weekly. A known vulnerability the code calls fails it, unless `.github/govulncheck-allow.txt` lists it for that module with the reason. Run it locally with `govulncheck` on your `PATH`, from the module's folder: `.github/scripts/govulncheck.sh` (`GOWORK=off` for the root module).
- `.github/workflows/codeql.yml` runs CodeQL on the Go code and the editor's JavaScript; its findings are the repository's code scanning alerts.
- Dependabot (`.github/dependabot.yml`) opens weekly pull requests into `main`: one for the GitHub Actions updates, grouped, and one per Go module updated, which bumps it in the root and `cmd/gottp` together (so the release build and `go install` link the same versions). It leaves `cmd/gottp`'s requirement on `github.com/roc-ops/gottp` to the release, and ignores the versions that need Go 1.26 (listed in the file) until the root module moves to Go 1.26: remove those ignores then. An update that raises a module's `go` version (Go 1.25 for the root module) is the owner's call.

### Comparison Tests

```bash
GOTTP_PYTHON=/path/to/.venv-ttp/bin/python go test ./test/comparison/... -v
```

See [test/comparison/README.md](test/comparison/README.md).

### TTP Test Suite

```bash
go test ./test/ttpsuite -v | grep -E 'suite:|repros:|parity:|snapshots:'
```

This needs no Python. `test/ttpsuite/known_failures.json` lists every case that doesn't match TTP yet. The test fails when a listed case starts passing, so remove the entry when a fix turns a case on. To add a repro for a bug, write `NAME.ttp` and `NAME.txt` under `test/ttpsuite/testdata/gottp-repros/` and run `record.py expect` with Python TTP to record TTP's result. See [test/ttpsuite/README.md](test/ttpsuite/README.md).

## Conventions

- **CHANGELOG**: add each user-visible change under `## [Unreleased]` in `CHANGELOG.md`.
- **Library format**: a change to what the library loader reads is an addition, a correction or a new format version ([ADR 0008](docs/adr/0008-format-version-promise.md)). Say which under `### Library format` in `## [Unreleased]`, and add an addition to the table in [Format version and additions](docs/PARSER_LIBRARY.md#format-version-and-additions). A change after which a library that loaded cleanly would stop loading, or would mean something else, needs a new format version and is not made without a decision.
- **Differences from Python TTP**: record each one in `test/comparison/KNOWN_DIFFERENCES.md` and in `docs/source/Differences from Python TTP.rst`. The two lists must agree.
- **Docs**: when behaviour changes, update `docs/USER_GUIDE.md`, `docs/MIGRATION_GUIDE.md` or the reference under `docs/source/` too.

## Code Style

- Follow standard Go conventions (Effective Go).
- Format new and changed code with `gofmt`.
- Run `go vet ./...` before submitting changes.
