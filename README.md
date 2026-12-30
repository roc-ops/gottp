<img src="editor/favicon.svg" alt="gottp icon" width="72" height="72" align="right">

# gottp

**Turn network CLI output into structured, checked data, with an LLM doing the tedious part.**

You have `show` commands from routers and switches. You want JSON you can trust: the same fields every time, typed values, and a loud failure when a new software version changes the output. gottp gets you there:

- It parses CLI text with **[TTP](https://github.com/dmulyalin/ttp) templates**, the readable template language network engineers already use, in a fast Go engine.
- It keeps your parsers in a **parser library**: one folder per platform and command, with the real samples, the approved output for each, and a YANG schema for the result.
- It **checks every parser** against its samples: every line is read (gate 1), every value fits the schema (gate 2), and the output matches what a person approved.
- It lets an **LLM write and fix parsers through MCP**, while saving, approving and anything that could leak device data stay with you.

> **Try it now in your browser:** **[roc-ops.github.io/gottp](https://roc-ops.github.io/gottp/index.html)**. Paste some `show` output, press ✨ Generate, and get a template. There's nothing to install, and the heuristic runs entirely in your browser.

## How it fits together

```
  show output ──► sample ──► template (you, the Generate heuristic, or an LLM)
                                 │
                                 ▼
                     gate 1: every line read?   gate 2: values fit the schema?
                                 │
                                 ▼
                     you approve the output ──► gottp test keeps it honest
```

There are four ways in, all using the same engine:

| | Use it when |
|---|---|
| **`gottp mcp`** | You want Claude, Copilot, Cursor or another MCP client to build and fix parsers in your library. |
| **The `gottp` command** | You work in a terminal or CI: add samples, run tests, approve output, export schemas. |
| **The browser editor** | You want to see it: write or generate a template, watch which lines match, open and save a library. |
| **The Go library** | You're writing a Go program that parses CLI output. |

## Install

With Go 1.25 or later:

```bash
go install github.com/roc-ops/gottp/cmd/gottp@v0.5.5
```

Or, with no Go, download the archive for your system (Linux, macOS or Windows, amd64 or arm64) from the [v0.5.5 release](https://github.com/roc-ops/gottp/releases/tag/v0.5.5), check it against `SHA256SUMS` (and, from v0.5.6 on, its attestation: [Verify a release](#verify-a-release)), and put `gottp` on your `PATH`. The binaries aren't code-signed: on macOS, if a downloaded `gottp` won't open, run `xattr -d com.apple.quarantine gottp`. `gottp version` prints the version you have.

<!-- The Go library alone needs only `go get github.com/roc-ops/gottp`. -->

### Verify a release

From v0.5.6 on, each release archive and its `SHA256SUMS` carry a signed [build provenance attestation](https://docs.github.com/en/actions/security-for-github-actions/using-artifact-attestations/using-artifact-attestations-to-establish-provenance-for-builds): a statement, signed through Sigstore, that this repository's release workflow built the file from the tagged commit. Check a download with the [GitHub CLI](https://cli.github.com/) (2.49 or later):

```bash
gh attestation verify gottp_v0.5.6_linux_amd64.tar.gz --repo roc-ops/gottp
sha256sum -c SHA256SUMS --ignore-missing   # macOS: shasum -a 256 -c SHA256SUMS --ignore-missing
```

`gh attestation verify` fails unless the file's SHA-256 digest matches an attestation that the workflow in `roc-ops/gottp` signed; with `--format json` it prints the attestation, which names the workflow run, the tag and the commit. Add `--signer-workflow roc-ops/gottp/.github/workflows/release.yml` to accept only the release workflow's attestations. Releases before v0.5.6 have `SHA256SUMS` only.

## Start a library

```bash
gottp init my-parsers && cd my-parsers

# a parser for one command (write brief.ttp yourself, or generate it in the editor;
# keep it, and your samples, outside the library folder)
gottp parser new --platform "Cisco IOS" --version 17.9 \
  --command "show ip interface brief" --template ../brief.ttp

# add real output as a sample
gottp sample add cisco-ios/17-9/show-ip-interface-brief ../sample1.txt --version 17.9 --asserted

gottp schema infer cisco-ios/17-9/show-ip-interface-brief   # writes the schema gate 2 checks every value against
gottp approve cisco-ios/17-9/show-ip-interface-brief   # shows the output, asks you first
gottp test                                             # run on every change, or in CI
```

Folder names are cleaned (`Cisco IOS` → `cisco-ios`, `17.9` → `17-9`), and a parser is named `<platform>/<version>/<command>`.

`gottp guard` scans the library for IP addresses, MACs, host names and secrets before you commit, and `gottp anonymize` replaces them with consistent fakes.

## Let an LLM work on it (MCP)

Add gottp to your MCP client's config:

```json
{
  "mcpServers": {
    "gottp": { "command": "gottp", "args": ["mcp", "--library", "/path/to/my-parsers"] }
  }
}
```

The model can then list your parsers, read them, parse new output, check a draft template against every sample, infer a schema, shrink a failing sample down to the lines that matter, and run the tests. A typical request:

> *"`show interfaces` on our 17.12 boxes stopped parsing. Find out why and fix the template."*

**You stay in charge:**

- The model can't save unless you start the server with `--allow-write`, and a save is refused unless it passes gate 1 and gate 2 on every sample.
- Approving output is yours alone. No tool approves, accepts a guard finding or exports.
- Every reply goes through the sample guard, so real addresses and host names don't reach the model. With `--anonymize`, the model sees only an anonymized copy.
- A template a model or the heuristic wrote isn't shown to the model with its samples until a person approves it.

The editor can offer the same kind of tools to an AI agent running in your browser (WebMCP, off by default).

## The browser editor

**[roc-ops.github.io/gottp](https://roc-ops.github.io/gottp/index.html)** runs the real engine in your browser (WebAssembly):

- **Generate** a template from your samples, using a built-in heuristic, a model in the browser, or your own model server (Ollama, LM Studio, llama.cpp, vLLM).
- See which template line matched which input line, and every problem in one list.
- **Open a library folder** (Chromium browsers) or a zip, then edit, test, approve and save parsers.

## The Go library

```go
compiled, err := gottp.CompileTemplate(`
<group name="interfaces">
interface {{ interface }}
 ip address {{ ip }}/{{ mask }}
 description {{ description }}
</group>`)
if err != nil {
    panic(err)
}

result, err := compiled.Parse(gottp.Inputs{"Default_Input": `
interface Loopback0
 ip address 192.0.2.1/32
 description router-id
!
interface Vlan10
 ip address 198.51.100.1/24
 description users
`}, nil, nil)
```

```json
[{"interfaces": [
  {"interface": "Loopback0", "ip": "192.0.2.1", "mask": "32", "description": "router-id"},
  {"interface": "Vlan10", "ip": "198.51.100.1", "mask": "24", "description": "users"}
]}]
```

Install with `go get github.com/roc-ops/gottp`. A compiled template is immutable, so you can share it between goroutines. `ParseStream` returns records one at a time for very large inputs: on a 24 MB capture, peak memory dropped from 752 MB to 24 MB. See the [User Guide](docs/USER_GUIDE.md).

## Compatibility with Python TTP

gottp reads TTP 0.10.1 templates, and most give the same results as Python TTP. The differences:

- Macros run as Starlark (Python-like) or JavaScript, not Python.
- Regexes run on Go's engine, so backreferences and lookaround don't compile.
- There's no database or HTTP loader.

The full list is in [Known differences](test/comparison/KNOWN_DIFFERENCES.md), and TTP's own test suite runs against gottp ([results](test/ttpsuite/README.md)).

> **Templates can do things.** As in TTP, a template can read files, write files and send syslog messages. For a template you didn't write, compile with `CompileOptions{Sandbox: true}`.

## Documentation

- [Parser libraries](docs/PARSER_LIBRARY.md): the library format, gates, the `gottp` command, MCP, the guard and the editor. For a project that builds on a library: [what the format version promises](docs/PARSER_LIBRARY.md#format-version-and-additions) and [how to name a parser from outside](docs/PARSER_LIBRARY.md#naming-a-parser-from-outside)
- [User Guide](docs/USER_GUIDE.md): the Go API, custom functions, source maps, YANG validation, streaming
- [Migration Guide](docs/MIGRATION_GUIDE.md): upgrading gottp, and moving from Python TTP
- [Template reference](docs/source/): TTP's syntax and functions
- [CHANGELOG](CHANGELOG.md) · [API docs](https://pkg.go.dev/github.com/roc-ops/gottp)

## License

MIT. See [LICENSE](LICENSE).
