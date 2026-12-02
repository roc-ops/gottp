# MCP for Go: SDK options, transport, structured failures

Research for [roc-ops/gottp#441](https://github.com/roc-ops/gottp/issues/441), part of the parser library map ([#433](https://github.com/roc-ops/gottp/issues/433)). Checked 2026-12-01 against the MCP specification, SDK source at the tagged release, and GitHub release data.

## Short answer

- **SDK:** use the official `github.com/modelcontextprotocol/go-sdk` (v1.9.0). It is stable (v1.x since 2025), co-maintained with Google, implements the current spec revision 2026-07-28, and gives typed tools with generated input/output schemas. `mark3labs/mcp-go` is a capable MIT alternative but adds nothing gottp needs.
- **Go version:** go-sdk v1.9.0 needs `go 1.25.0`; its `main` branch already needs `go 1.26.0`. gottp's `go.mod` says `go 1.24.0`, and Go 1.24 has been out of support since Go 1.26 shipped. Adding MCP means raising the Go floor of whichever module imports it.
- **Transport:** stdio first (one subprocess per client, no network, simplest data-guard story). Streamable HTTP is optional later, and if added must bind to localhost.
- **Browser/wasm:** the SDK *compiles* for `js/wasm`, but a page cannot act as an MCP server for an external LLM: stdio needs a process and Streamable HTTP needs a listening socket. The MCP server must be a **native binary**. (WebMCP is a different, browser-local API; see below.)
- **Failure reports:** a parser that fails validation is a *successful* tool call whose structured result is the failure report. Reserve `isError: true` for the tool itself not working (bad arguments, missing file). The typed go-sdk handler drops structured output on error results, which fits that split.
- **Packaging:** ship MCP as a subcommand of the gottp CLI (`gottp mcp`), in a nested Go module such as `cmd/gottp/go.mod`, as gopls does with `gopls mcp`. The repo already uses a nested module for `editor/wasm`.

## 1. SDK options

| | Official go-sdk | mark3labs/mcp-go | metoro-io/mcp-golang |
|---|---|---|---|
| Latest release | v1.9.0, 2026-11-30 | v1.7.0, 2026-11-30 | v0.16.1, 2026-02-25 |
| Licence | Apache-2.0 (new code), with older contributions still MIT during a relicensing transition | MIT | MIT |
| Latest spec | 2026-07-28 (v1.7.0+) | 2026-07-28 (`LATEST_PROTOCOL_VERSION`) | not checked; pre-1.0 and quiet since February |
| `go` directive at latest tag | 1.25.0 (main: 1.26.0) | 1.25.5 | not checked |
| Stars (2026-12-01) | ~5.4k | ~9.3k | ~1.2k |

Sources: GitHub releases and repo metadata via `gh api` for each repo; [go-sdk LICENSE](https://github.com/modelcontextprotocol/go-sdk/blob/main/LICENSE); `go.mod` at each tag; [go-sdk README "Version Compatibility"](https://github.com/modelcontextprotocol/go-sdk#version-compatibility); `mcp/version.go` in mcp-go v1.7.0.

Notes:

- **go-sdk** describes itself as "The official Go SDK for Model Context Protocol servers and clients. Maintained in collaboration with Google." Its README says "New releases of the SDK target only supported versions of Go" ([go.dev release policy](https://go.dev/doc/devel/release#policy): each major release is supported until two newer ones exist). The last go-sdk release with `go 1.24.0` was v1.4.0, which supports only spec 2025-11-25 and earlier. Pinning that old release to avoid a Go bump is not worth it.
- go-sdk runtime dependencies are small: `google/jsonschema-go`, `segmentio/encoding`, `uritemplate`, `golang-jwt`, `x/oauth2`, `x/time`, `x/tools`.
- Real users: `github/github-mcp-server` requires `go-sdk v1.9.0`; gopls (`golang.org/x/tools/gopls`) requires `go-sdk v1.8.0` (their `go.mod` files, 2026-12-01).
- **mcp-go** says in its README that it "is under active development, as is the MCP specification itself. Core features are working but some advanced capabilities are still in progress." It has helpers such as `NewToolResultStructured`, `NewToolResultError` and `NewStructuredToolHandler[TArgs, TResult]` (`mcp/utils.go`, `mcp/typed_tools.go`).

## 2. Transports (spec 2026-07-28)

The spec defines two standard transports ([Transports overview](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports)):

- **stdio:** "the client launches the MCP server as a subprocess." Messages are newline-delimited JSON-RPC; "The server **MUST NOT** write anything to its `stdout` that is not a valid MCP message"; the server "**MAY** write UTF-8 strings to `stderr` for any logging purposes"; servers "**SHOULD** exit promptly when their standard input is closed" ([stdio](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/stdio)). For gottp this means CLI logging must go to stderr in MCP mode.
- **Streamable HTTP:** "each message is an HTTP POST to a single MCP endpoint." Revision 2026-07-28 removed protocol-level sessions and the GET stream. Security: "Servers **MUST** validate the `Origin` header on all incoming connections to prevent DNS rebinding attacks"; "When running locally, servers **SHOULD** bind only to localhost (127.0.0.1)"; "Servers **SHOULD** implement proper authentication" ([Streamable HTTP](https://modelcontextprotocol.io/specification/2026-07-28/basic/transports/streamable-http)).

2026-07-28 is also a protocol-era change: no `initialize` handshake, with per-request `_meta` and `server/discover`. Servers that want older clients must fall back to the earlier behaviour. The SDKs handle this; gottp should not hand-roll the protocol.

go-sdk support (v1.9.0 source, `mcp/transport.go`, `mcp/streamable.go`): `StdioTransport`, `IOTransport`, `InMemoryTransport`, `CommandTransport` (client), and `NewStreamableHTTPHandler(getServer, *StreamableHTTPOptions)` with `Stateless`, `JSONResponse`, `CrossOriginProtection` and default-on localhost DNS-rebinding protection (`DisableLocalhostProtection` turns it off). The legacy HTTP+SSE transport is still present but deprecated by the spec.

**Recommendation:** use stdio only for the first version. MCP clients launch the CLI binary, and nothing listens on a port. That matters for the sample guard: an external LLM counts as leaving the machine, and stdio keeps the only way out the MCP response itself. Add Streamable HTTP later only if a use case needs a long-lived shared server, and then bind to localhost behind the SDK's protections.

## 3. Can MCP run in the browser / wasm build?

- **It compiles.** A probe module importing `go-sdk/mcp` v1.9.0 (server with a typed tool, `InMemoryTransport`) built cleanly with `GOOS=js GOARCH=wasm` (about 14 MB unstripped, versus about 11 MB native). mcp-go v1.7.0 compiles for `js/wasm` too. Neither package uses build tags to exclude wasm.
- **It cannot serve an external LLM.** stdio needs the client to spawn a process, and Streamable HTTP needs a listening HTTP endpoint. A browser page can do neither, so an MCP server reachable by external LLM clients (desktop apps, CLIs, IDEs) must be a native binary.
- **What wasm could do:** run an MCP *client*, or use `InMemoryTransport` within a page. Neither serves the map's goal of serving external LLMs.
- **WebMCP is not MCP transport.** The W3C Web Machine Learning CG [WebMCP draft](https://webmachinelearning.github.io/webmcp/) (Draft Community Group Report, 1 December 2026, "not a W3C Standard nor is it on the W3C Standards Track") defines `document.modelContext.registerTool({name, description, inputSchema, outputSchema, execute})` for in-page or in-browser agents. It is a browser-local JavaScript API, not JSON-RPC over stdio/HTTP, and browser support is still behind origin trials. It could later let the editor expose the same tools to a browser's own agent, through a thin JS shim over the existing wasm exports. Treat it as a separate, optional track.

So the "one shared engine" is the gottp Go package. The editor reaches it via wasm and the CLI/MCP binary reaches it natively. The MCP layer belongs only in the native binary.

## 4. Structured results and errors (for failure reports)

The spec ([Tools](https://modelcontextprotocol.io/specification/2026-07-28/server/tools)) says:

- `structuredContent` "can be any JSON value ... that conforms to the tool's `outputSchema` if one is defined"; "a tool that returns structured content SHOULD also return the serialized JSON in a TextContent block."
- With an `outputSchema`, "Servers **MUST** provide structured results that conform to this schema. Clients **SHOULD** validate structured results against this schema."
- Two kinds of error. **Protocol errors** (unknown tool, malformed request, server errors) are JSON-RPC errors. **Tool execution errors** ("API failures, Input validation errors ..., Business logic errors") are results with `isError: true`, so "language models can use [them] to self-correct." Clients "**SHOULD** provide tool execution errors to language models."
- The spec does not say whether `structuredContent` may appear alongside `isError: true`.

go-sdk behaviour (v1.9.0, `mcp/tool.go`, `mcp/server.go`, `mcp/protocol.go`):

- `mcp.AddTool[In, Out](server, &mcp.Tool{...}, handler)` derives `inputSchema` from `In` and `outputSchema` from `Out` (via `jsonschema` struct tags). It validates input before the handler runs, validates the marshalled `Out` against the output schema, sets `StructuredContent`, and fills `Content` with the JSON text when it is empty.
- If the handler returns a plain Go `error`, the SDK sets `IsError: true` with the error text in `Content` (`SetError`). A returned `*jsonrpc.Error` becomes a protocol error instead.
- On an error result, **structured output is skipped** ("Skip for an error result too: out is not a tool result then, and its zero value may not satisfy the output schema"). A typed tool cannot return a structured failure report with `isError: true`. The low-level `Server.AddTool` with a raw `ToolHandler` could, but it gives up schema validation.

**Recommended shape for gottp:**

- A tool such as `run_parser` / `run_tests` returns a typed result: `{status: "pass" | "fail", results: [...], failureReports: [...]}`. Each failure report follows the glossary term (input, template, schema and failing rule, enough to reproduce) and is published in `outputSchema`. A failing parser is a correct answer about the parser, not a tool error, so the LLM gets machine-readable failure reports it can act on. This keeps one failure report format across editor, CLI (`--json`) and MCP.
- `isError: true` (a plain Go error from the handler) is for the call itself failing: unknown platform/command, unreadable library path, bad arguments, and a **sample guard block**. A guard block's message should say what was detected and how to clear it (scrub or mark OK) without echoing the sensitive values.
- Run the sample guard on every structured and text payload before returning it, since both reach the LLM.

## 5. How Go projects ship an MCP server next to a CLI

- **gopls**: a subcommand of the existing binary. `gopls mcp` "runs a standalone gopls instance that speaks MCP over stdin/stdout". An attached HTTP mode (`gopls serve -mcp.listen=localhost:8092`) shares the LSP session. It has a `-instructions` flag that prints model guidance ([gopls MCP docs](https://github.com/golang/tools/blob/master/gopls/doc/features/mcp.md)). gopls is a nested module (`golang.org/x/tools/gopls`, its own `go.mod`) inside x/tools, so its dependencies, including go-sdk, don't reach x/tools library users.
- **github-mcp-server**: a dedicated MCP binary (`cmd/github-mcp-server`, with a `stdio` subcommand plus HTTP), distributed as a release binary and a Docker image ([repo](https://github.com/github/github-mcp-server)).

**Recommendation for gottp:** one `gottp` CLI binary with an `mcp` subcommand (stdio), sharing code with the CLI's `test`/`run` commands so CLI `--json` output and MCP `structuredContent` are the same failure report type. Put the binary in a nested module (for example `cmd/gottp/go.mod` with `replace github.com/roc-ops/gottp => ../..`), following the existing `editor/wasm/go.mod`. That keeps go-sdk and its Go ≥1.25 requirement out of the library's `go.mod`, so library consumers and the wasm build are unaffected. Raising the root module off unsupported Go 1.24 is worth doing on its own, but this layout avoids making it a blocker.

## Open points for the spec

- Exact tool list and names (spec rule: 1-128 chars, `[A-Za-z0-9_.-]`, deterministic `tools/list` order).
- Whether to expose library contents as MCP *resources* (read-only) as well as tools.
- Whether the editor should later register the same tools through WebMCP.
