# Research: capturing device output into the editor from the browser

*Issue [#478](https://github.com/roc-ops/gottp/issues/478), written 2026-12-03. It feeds the editor layout spec [#479](https://github.com/roc-ops/gottp/issues/479) ("Pending: device capture"). This branch is never merged; the file is the research record.*

## Question

Can the browser editor, a static page at https://roc-ops.github.io/gottp, connect to a network device, run show commands, and put each command's output into its own named input tab? If it can, what is the best way to build it, and what does it cost the user?

## Short answer

**Yes, but every live route needs something outside the page.** A web page can't open a TCP connection, so a live SSH session from the github.io page always needs one of these: a WebSocket-to-TCP relay that someone runs, a helper program on the user's machine, or a separately installed app (Isolated Web App, managed Chrome only). None of them is free, and none of them belongs in the layout redesign.

**What fits #479 as a fifth PR is capture without a live connection:** a **Capture** rail panel that writes a capture script for the user's own `ssh`, imports the resulting files (or one pasted session log) as one named input per command, and sets the template's `input="…"` names. It needs no relay, no new dependency, no change to `gottp.wasm`, and works in Chrome, Firefox and Safari.

**What should wait:** a `gottp capture` command (CLI first), then, if people want it live, a localhost mode of that command the page can talk to. An SSH client compiled into the editor's WASM, over a relay the user runs, is feasible and cheap in bytes (measured below: +0.20 MB gzip), but it moves credentials into the page and needs a relay with `wss://` and an Origin allow-list, so it is a later, opt-in feature. An unkernel guest and an Isolated Web App build are not worth it for this use.

## Contents

1. [The constraint](#1-the-constraint)
2. [The five approaches](#2-the-five-approaches)
3. [Comparison](#3-comparison)
4. [Spike: SSH in the editor's Go WASM](#4-spike-ssh-in-the-editors-go-wasm)
5. [Security](#5-security)
6. [Device realities](#6-device-realities)
7. [Captured output, the guard and the library](#7-captured-output-the-guard-and-the-library)
8. [Recommendation](#8-recommendation)
9. [UI sketch: the Capture panel](#9-ui-sketch-the-capture-panel)
10. [Questions for the owner](#10-questions-for-the-owner)
11. [Sources](#11-sources)

## 1. The constraint

- **A page has no TCP.** Browsers give a page `fetch`, WebSocket, WebTransport and WebRTC. None of them speaks SSH to port 22. The Direct Sockets API (`TCPSocket`) exists, but Chrome only exposes it to Isolated Web Apps, "restricted to Isolated Web Apps (IWAs)" ([Chrome: Direct Sockets](https://developer.chrome.com/docs/iwa/direct-sockets)). Mozilla's position on Direct Sockets is negative ("harmful", [mozilla/standards-positions#431](https://github.com/mozilla/standards-positions/issues/431)); WebKit has given no signal ([WebKit/standards-positions#184](https://github.com/WebKit/standards-positions/issues/184)).
- **So SSH bytes must be carried over a WebSocket to something that opens the TCP connection**: a relay (websockify, a Wisp server), a local helper, or nothing at all (the user's own `ssh`).
- **The page is `https://`.** It can only open `wss://` to remote hosts (mixed content). For `ws://127.0.0.1` and `ws://localhost`:
  - Chrome and Firefox treat loopback as potentially trustworthy and allow it. From **Chrome 147 (April 2026)** the Local Network Access check also covers WebSockets: a public page connecting to a loopback or private address triggers a permission prompt ("Apps on device"), and a denial blocks it ([Chrome: Local Network Access](https://developer.chrome.com/docs/modern-web-guidance/guides/security/local-network-access); [Intent to Ship](https://groups.google.com/a/chromium.org/g/blink-dev/c/cwu_RUmBpzY/m/hk8YuZDWHgAJ)).
  - **Safari blocks `ws://127.0.0.1` from an `https://` page as mixed content** ([WebKit bug 171934](https://bugs.webkit.org/show_bug.cgi?id=171934), open since 2017). A localhost helper would need `wss://` with a certificate Safari trusts.
- **GitHub Pages can't set headers.** The live page sends no COOP/COEP headers (checked with `curl -I` on 2026-12-03), so it isn't cross-origin isolated. That matters for unkernel (one CPU only), not for the other options.
- **The editor is heavy already.** `gottp.wasm` is 54,856,680 bytes raw and served gzipped at 11,702,074 bytes (GitHub Pages sets `content-encoding: gzip`, `cache-control: max-age=600`; checked 2026-12-03).

## 2. The five approaches

### (a) unkernel guest with OpenSSH

unkernel boots Linux compiled to wasm in the tab; the guest's TCP goes to a pluggable backend: Wisp over a WebSocket, a Tailscale/headscale client in JS (WireGuard frames over DERP), or, in an IWA, Direct Sockets (earlier unkernel research, `01-unkernel-primer.md`, `02-iwa-direct-sockets.md`, from [pithings/unkernel](https://github.com/pithings/unkernel) source).

- **Measured in the earlier unkernel spike** (`spike/roc-sim/README.md`, Chrome 158): a Wisp-backed VM up in 0.3 s, `apk add openssh-client` over Wisp in 2.9 s, SSH to a lab router and a command run in 0.37 s. So it works.
- **Download:** about 10 MB for engine plus Alpine (primer), with the kernel at about 4.8–5.3 MB gzip (`03-spike-results.md`), plus the OpenSSH client packages (fetched through the relay, or shipped). That is on top of the editor's 11.7 MB.
- **Browser support:** needs JSPI: Chrome/Edge 137+, Firefox 153+, Safari 27+ (primer, from the unkernel README). On github.io the guest gets one CPU (no cross-origin isolation); enough for `ssh`.
- **Relay:** still needed. The public `wisp.unkernel.dev` accepts only allow-listed Origins and is someone else's server (primer), so the user runs their own Wisp server (with `wss://` for the github.io page) or joins a tailnet with an auth key.
- **What it adds over (b):** a real OpenSSH (`~/.ssh/config` semantics, `expect`, every legacy algorithm), and a Linux shell for scripting. **What it costs:** a second, young runtime (single main author, APIs still moving, per the primer), 10+ MB, and a relay anyway.
- **Verdict:** right tool for a browser "field kit" (console over WebUSB/Web Serial, SSH, SNMP; earlier unkernel research, `30-…`, and the "Offline Linux Wi-Fi Tool Concept" thread, where the FTDI serial driver bound in the guest). Too much for "run five show commands".

### (b) SSH client in the editor's Go WASM over a WebSocket-to-TCP relay

`golang.org/x/crypto/ssh` is pure Go and builds for `GOOS=js GOARCH=wasm`. `ssh.NewClientConn` takes any `net.Conn`, so a small adapter that wraps a browser WebSocket (via `syscall/js`) as a `net.Conn` is all the transport it needs. No Linux guest.

- **Size:** measured (section 4): **+1.01 MB raw, +0.20 MB gzip** when linked into `gottp.wasm`; a standalone SSH-only module is 6.2 MB raw / 1.7 MB gzip.
- **Start-up:** nothing extra beyond the engine load the editor already does; an SSH handshake is milliseconds of CPU plus network round trips.
- **Browser support:** Chrome, Firefox, Safari (plain WebSocket + Go WASM, which the editor already needs).
- **Relay options:**
  - **websockify**: one WebSocket = one TCP connection; target fixed per instance or chosen with a token plugin; `wss://` with `--cert`/`--key`; optional auth plugins ([novnc/websockify](https://github.com/novnc/websockify)).
  - **Wisp**: many TCP (and optionally UDP) streams over one WebSocket, with flow control (CONTINUE packets). v1 defines no auth ("used for gatekeeping in order to establish password-based authentication" via the URL prefix only); **v2 adds password (0x02) and Ed25519 key (0x03) auth extensions** ([wisp-protocol v1](https://github.com/MercuryWorkshop/wisp-protocol/blob/main/protocol.md), [v2](https://github.com/MercuryWorkshop/wisp-protocol/blob/v2/protocol.md)).
  - Whoever runs the relay must give it `wss://` (a real certificate, since browsers don't prompt to trust a self-signed cert for a WebSocket), check `Origin` against `https://roc-ops.github.io`, authenticate users, and allow-list targets (a destination allow-list; the unkernel spike found wisp-js's `allow_private_ips` all-or-nothing and scoped it with iptables, `roc-sim/README.md`).
- **Effort:** WebSocket `net.Conn` adapter, exec/shell runner, host-key store, a small JS API, UI: roughly one to two weeks with tests. And it **changes `gottp.wasm`**, which #479's constraints rule out for this pass.

### (c) A small local helper the page talks to

A program on the user's machine, for example `gottp capture --serve`, that listens on `127.0.0.1` and runs the SSH session for the page.

- **Best credential story of the live options:** the helper can use the user's own `ssh` (their `~/.ssh/config`, agent, jump hosts, known_hosts) or `x/crypto/ssh` with the agent. The page never sees a secret.
- **Relay:** none beyond the helper; nothing on the internet sees anything.
- **Download/start-up:** the `gottp` binary the user may already have; instant.
- **Browser support:** Chrome (with the Local Network Access prompt, Chrome 147+), Firefox, and Edge. **Not Safari** with `ws://127.0.0.1`; it would need `wss://` and a trusted local certificate.
- **Security work:** the helper must refuse any Origin but the editor's (`https://roc-ops.github.io`, plus `http://localhost` for development), require a one-time token printed in the terminal (any page can try to open `ws://127.0.0.1`, so Origin plus token, not Origin alone), bind to loopback only, and run only the commands the user approved (show commands, never config mode).
- **Effort:** the CLI capture itself (shared with the recommended `gottp capture`), plus a small loopback server: about a week on top.

### (d) Isolated Web App build of the editor with Direct Sockets

- **Works**, technically: `new TCPSocket(host, 22)` gives Web Streams, and `x/crypto/ssh` or a JS SSH library runs over them. No relay at all.
- **But** it's a separate, signed Web Bundle the user installs, not the github.io page. Direct Sockets needs the `direct-sockets` and `cross-origin-isolated` permissions policy and a strict CSP with Trusted Types ([Chrome: Direct Sockets](https://developer.chrome.com/docs/iwa/direct-sockets); [IWA intro](https://developer.chrome.com/docs/iwa/introduction)). The editor loads Monaco from jsDelivr today; an IWA must bundle it.
- **Who can install it:** ChromeOS; Windows/macOS/Linux Chrome mainly through enterprise policy (`IsolatedWebAppInstallForceList`) or a developer flag. Unmanaged consumer installs were not confirmed (earlier unkernel research, `02-…`). **No Firefox or Safari**, and nothing announced.
- **Verdict:** a second distribution channel for a minority of users. Don't.

### (e) No live connection: capture outside, import into the editor

The user's own SSH (or a future `gottp capture`) runs the commands; the editor imports the output.

- **Setup:** none, or a copy-and-paste of a generated script.
- **Relay:** none. **Download:** none. **Browser support:** everything (file input and drag-and-drop work everywhere; the File System Access API folder picker is Chromium-only but optional).
- **Credentials:** stay in the user's terminal and SSH agent.
- **What the editor needs:** import several files as several named inputs, split one pasted session log into commands, and generate a capture script. All plain JavaScript in the editor; no engine or WASM change.
- **Effort:** a few days for the panel and its tests.

## 3. Comparison

| | (a) unkernel + OpenSSH | (b) Go WASM SSH + relay | (c) local helper | (d) IWA + Direct Sockets | (e) import, no live link |
|---|---|---|---|---|---|
| **User setup** | Run or get a Wisp relay (or tailnet auth key) | Run or get a websockify/Wisp relay with `wss://` | Install `gottp`, run `gottp capture --serve`, paste a token | Install a signed IWA (managed Chrome or flag) | None; run a script in their own terminal |
| **Infrastructure, who runs it** | Wisp server near the devices, run by the user's team | Relay near the devices, run by the user's team | None (user's machine) | None | None |
| **Extra download** | ~10 MB+ (kernel, Alpine, OpenSSH) | +0.20 MB gzip in `gottp.wasm` (measured) | 0 in the page | Whole editor, Monaco included, in the signed bundle | 0 |
| **Start-up** | VM ~0.3 s + package install ~3 s (spike), or a snapshot | ~0 beyond today's engine load | ~0 | ~0 | 0 |
| **Chrome** | 137+ | yes | yes (LNA prompt, 147+) | IWA only | yes |
| **Firefox** | 153+ | yes | yes | no | yes |
| **Safari** | 27+ | yes | **no** over `ws://` loopback | no | yes |
| **From the github.io page** | Yes, with a `wss://` relay that allows that Origin | Yes, with a `wss://` relay that allows that Origin | Yes, if the helper allows that Origin (not Safari) | **No** (separate app) | Yes |
| **Where credentials live** | Typed into the guest (page memory) | Typed into the page (WASM memory) | User's SSH agent/config; never in the page | Typed into the app | User's terminal/agent |
| **What the transport sees** | Relay: target host:port, timing, SSH ciphertext | Same | Nothing leaves the machine except SSH | Nothing (direct) | Nothing |
| **Build effort** | Weeks + an unkernel dependency | 1–2 weeks; changes `gottp.wasm` | ~1 week after `gottp capture` | Weeks + packaging + signing | Days |
| **Fits #479 PR 5** | No | No (touches `gottp.wasm`) | No (needs the CLI first) | No | **Yes** |

## 4. Spike: SSH in the editor's Go WASM

Throwaway, outside the repo (`git archive origin/parser-library` into a temp folder). No connection to any device, no credentials.

- **Method:** built `editor/wasm` with the Makefile's settings (`GOTOOLCHAIN=go1.25.3`, `GOOS=js GOARCH=wasm`, `-trimpath -buildvcs=false`), then again with one extra file that calls `ssh.NewClientConn` over a `net.Pipe`, with password and keyboard-interactive auth, `RequestPty` and `Session.Output` (so the client, auth, PTY and exec code are all linked). `golang.org/x/crypto` v0.43.0 is already in the module graph (indirect), so this adds no new module.
- **The baseline build is byte-identical in size to the committed `gottp.wasm`** (54,856,680 bytes), so the comparison is fair.

| Build | Raw | gzip -9 |
|---|---|---|
| `gottp.wasm` (baseline, = committed) | 54,856,680 | 11,879,315 |
| `gottp.wasm` + `x/crypto/ssh` client | 55,869,529 (**+1,012,849, +1.8%**) | 12,080,141 (**+200,826, +1.7%**) |
| SSH-only module (Go runtime + `x/crypto/ssh`) | 6,166,485 | 1,677,817 |

- Linking SSH into the engine is cheapest overall; a separate, lazily loaded module costs 1.7 MB gzip but only for people who use capture, and keeps `gottp.wasm` untouched.
- **Old devices:** `x/crypto/ssh` keeps legacy algorithms behind an explicit opt-in. `ssh.InsecureAlgorithms()` in v0.43.0 lists key exchanges `diffie-hellman-group14-sha1`, `diffie-hellman-group1-sha1`, `diffie-hellman-group-exchange-sha1`; ciphers `aes128-cbc`, `3des-cbc`, `arcfour*`; host keys `ssh-rsa`, `ssh-dss`. Many older network devices need some of these; a client would offer them only after the user ticks "allow legacy algorithms for this device".
- Not built: the WebSocket `net.Conn` adapter, or a real session. That is the next spike if (b) is ever picked.

## 5. Security

### Where credentials live, and who can see them

| Approach | Credential | Who can see it |
|---|---|---|
| (a), (b) | Password or key typed into the page | The page's JS/WASM memory; any script on the page (the editor loads Monaco from jsDelivr, so a compromised CDN file could read it); browser extensions with page access. Never stored: no "remember password". Private keys in a page are worse; prefer passwords or keyboard-interactive, and say so. |
| (c) | User's SSH agent, keys, `~/.ssh/config` | The helper process (the user's own `gottp`). The page sends only host and commands. |
| (d) | Typed into the app | The app only (bundled, signed code, strict CSP), the best of the in-browser options. |
| (e) | User's terminal | Nobody new. |

**Host keys:** (b) must check host keys (trust on first use, then pinned per host in the browser, with a clear "host key changed" refusal). `ssh.InsecureIgnoreHostKey` is for the spike only.

### What each relay sees

- **websockify / Wisp carrying SSH:** the target host and port, connection times, byte counts, and the user's source address. The SSH session itself is end-to-end encrypted between the page and the device, so the relay can't read commands, output or the password, **as long as the client checks host keys** (without that, the relay could be a man in the middle).
- **Wisp carrying telnet or anything unencrypted:** everything, in the clear (earlier unkernel research, primer). Don't offer telnet over a relay.
- **The relay is also an open door** into the network it sits in: anyone who can reach it and pass its checks can open TCP connections to the allowed targets. So: `wss://` only, Origin check, user auth (Wisp v2 password or Ed25519, websockify auth plugin, or a reverse proxy in front), a destination allow-list of management addresses and port 22, and logs. Run it inside the network it serves, never as an open internet service.
- **Tailscale (option (a) only):** WireGuard end to end; DERP servers see only encrypted frames.

### Origin allow-lists

- A relay or helper should accept `Origin: https://roc-ops.github.io` (and `http://localhost:<port>` for development), and nothing else. Origin protects the user from other web pages; it doesn't protect the relay from a non-browser client, which is why auth is needed too.
- A fork of the editor hosted elsewhere has a different Origin; the relay's owner adds it deliberately.

### Consumer neutrality (ADR 0001)

Capture is generic: commands, input names, files. Nothing in the format, the UI or the examples names a particular consumer, platform layout or network. Examples use invented devices (`edge-1`, `core-1`) and documentation addresses (192.0.2.0/24, 198.51.100.0/24, 203.0.113.0/24).

## 6. Device realities

These apply to every approach that runs commands, including a generated script.

- **Exec channel versus interactive shell.**
  - `ssh host "show version"` (an SSH exec request; `Session.Output` in Go) is simplest: one command per channel, output ends when the channel closes, no prompt matching, and usually no paging because there is no PTY. Many network operating systems accept it.
  - Some devices reject exec requests, allow only one channel per connection, or need a PTY to behave. Then the client opens a shell with a PTY and must: disable paging, send each command, read until the prompt comes back, strip the echoed command and the prompt, strip ANSI escapes and backspaces, and normalise CRLF.
  - Default: exec, one connection reused for several channels, falling back to one connection per command, then to an interactive shell. The capture records which mode it used.
- **Paging.** In an interactive shell, paging must be turned off first; the command depends on the platform: `terminal length 0` (many CLIs), `terminal pager 0`, `set cli screen-length 0`, `screen-length 0 temporary`, `no page`. The capture profile holds a "before" command list per platform; the user can edit it. As a safety net, a reader that sees a `--More--`-style pager prompt answers with a space and strips the prompt from the output.
- **Prompts.** Prompt detection is a regular expression ending at the line end with no newline after it (for example `^[\w.\-/()]+[#>$%]\s*$`), learnt from the first prompt after login. Hostnames with odd characters and banners that look like prompts break naive matching; keep the learnt prompt exact.
- **Long or slow output.** Large tables (`show ip route` on a full table, `show running-config`) can be megabytes and take tens of seconds. Use an idle timeout (no bytes for N seconds) plus an overall cap, a size cap with a clear "truncated" mark, and streaming into the tab rather than one big string. Wisp has its own flow control (CONTINUE), and WebSocket framing is fine for megabytes.
- **Several commands to named inputs.** The user lists commands; each gets an input name, derived from the command (`show ip arp` → `show_ip_arp`) and editable, following the input naming rules in #479. The template routes groups with `input="show_ip_arp"` (TTP behaviour, already in gottp). One capture = one set of inputs.
- **Read-only.** Capture runs show/display commands only. A client should refuse obvious configuration commands (`conf`, `configure`, `edit`, `commit`, `write`, `delete`, `reload`) unless the user overrides it, and never send anything the user didn't see.
- **Session limits and logging.** Devices limit sessions per user (VTY lines) and log every command through AAA; batching commands in one connection keeps the footprint small.

## 7. Captured output, the guard and the library

`docs/PARSER_LIBRARY.md` already sets the rules; capture must fit them, not add a new path.

- **Captured output is real device data.** It holds real addresses, host names, serials and sometimes secrets (`show running-config`). It stays local until something exports it.
- **Scratch pad:** a capture lands in input tabs like a paste. Nothing is exported, so the guard doesn't run, as today: "editing, folder saves and the working copy are local and not guarded" (PARSER_LIBRARY.md, *Person steps, the guard and exports in the editor*). Two things to note in the UI:
  - the editor already keeps its current state in `localStorage` (`gottp_state`) and saved workspaces there too (`gottp_workspaces`, `editor/js/app.js`), and Export writes inputs to a JSON file; so a captured `show running-config` is real data at rest in the browser as soon as it is in a tab. The Capture panel says so, and offers to clear it;
  - the passive guard marks can run on scratch-pad inputs too (the engine's `engineGuard` over one file), so the user sees findings before they share a workspace export. This is optional and uses the existing bridge call.
- **Into a library:** a captured output becomes a sample only through library mode's existing add-sample path (if it exists; #479 leaves the builder to check). Then everything already in place applies: passive finding marks while the sample is open; the guard blocks any export (zip, failure reports) while findings are unaccepted; **Anonymize** (a person step, keyed, self-checked, never over MCP) rewrites the sample and approved output consistently; the anonymizer key stays in the browser's own key store, never in the library or zip.
- **Through a relay:** for (a) and (b), raw output travels inside the SSH encryption, so the relay can't read it. For (c) it travels over loopback only. That matters: "the guard runs whenever parser data leaves the machine", and a design where the relay could read output would be data leaving the machine without the guard.
- **Capture metadata:** a capture can record the commands, the input names, the time and the mode (exec or shell). It should not record the device's address or user name by default; if it does, those are findings too (`ipv4`, `hostname`, `username`).

## 8. Recommendation

### For #479, as PR 5: a Capture panel with no live connection (option (e))

Small, local, all browsers, and it builds directly on PR 4 (multiple inputs). It does not change `gottp.wasm`, adds no dependency, and touches no library-mode behaviour.

1. **Command list → input names.** The user enters commands, one per line; each gets an editable input name. "Apply" creates the input tabs (empty) and can insert `input="…"` hints into the template on request.
2. **Capture script.** From the list, the panel writes a script for the user's own terminal, POSIX shell and PowerShell, that runs each command over the user's own `ssh` (exec mode, one file per command, named by input), with an optional "before" command for paging. The user copies it and runs it; the editor never sees the host or the credentials.
3. **Import.** Drop several files, pick a folder, or open a capture bundle: each file becomes the input with its name (`show_ip_arp.txt` → `show_ip_arp`), replacing or adding tabs after a confirmation.
4. **Split a session log.** Paste one long terminal log; the panel finds `prompt + command` lines, shows the split for confirmation, and fills one tab per command. This covers people who already capture with a terminal emulator's logging.
5. **Notes in the panel:** captured output is real data; it stays in this browser until exported; library exports go through the guard.

Tests in the `editor/test/*.test.js` style for the non-DOM logic: name derivation and uniqueness, script generation (quoting), log splitting, bundle parsing.

**Capture bundle format.** The editor's Export already writes `{ "inputs": { "<name>": "<text>" }, …, "version": "1.0" }`. A capture bundle can be that same shape (only `inputs`, plus optional `captured_at` and `commands`), so Import reads it with no new format. Or a folder/zip of `<input name>.txt` files. Both are consumer-neutral.

### Wait for a separate issue

- **`gottp capture` (CLI).** Reads a list of commands and a host, runs them (system `ssh` or `x/crypto/ssh`, exec first, shell fallback, paging profiles), and writes the capture bundle. Useful on its own for CI and scripted sample collection, and the base for the next item. `x/crypto` is already in the module graph.
- **Live from the page via the local helper (option (c)).** `gottp capture --serve` on loopback with Origin check and a one-time token. Chrome, Firefox and Edge; Safari users fall back to import. The Capture panel gains a "Connect to local helper" section. Credentials never enter the page.
- **WASM SSH over a user-run relay (option (b)).** Only if there's real demand from people who can't install anything but do run a relay. Lazy-load an SSH module (1.7 MB gzip) rather than growing `gottp.wasm`, check host keys, never store passwords, document the relay requirements (`wss://`, Origin, auth, destination allow-list).

### Don't

- **unkernel (a)** for capture: 10+ MB and a young runtime to run `ssh`, and it still needs a relay. Keep it for a separate field-kit idea (console over WebUSB, SNMP).
- **IWA (d):** a second, signed distribution that only managed Chrome can install.

## 9. UI sketch: the Capture panel

The rail gains 📡 **Capture** under 🧩 Context. The panel follows #479's one-panel-at-a-time rule.

```
┌──┬────────────────────────────────┬┬───────────────────────────
│📚│ CAPTURE                     ✕  ││ Input
│✨│                                ││ [show_version][show_ip_arp][show_int_brief][+]
│🧩│ Commands → inputs              ││
│📡│ ┌────────────────────────────┐ ││
│⚙ │ │ show version   show_version│ ││
│  │ │ show ip arp    show_ip_arp │ ││
│  │ │ show int brief show_int_br…│ ││
│  │ │ + add command              │ ││
│  │ └────────────────────────────┘ ││
│  │ Paging: [terminal length 0  ▾] ││
│  │ [ Create input tabs ]          ││
│  │                                ││
│  │ ① Get the output               ││
│  │  Script for your terminal:     ││
│  │  (•) sh  ( ) PowerShell        ││
│  │  host [edge-1           ]      ││
│  │  [ Copy script ]               ││
│  │                                ││
│  │ ② Bring it in                  ││
│  │  [ Import files… ] [ Folder… ] ││
│  │  [ Paste a session log… ]      ││
│  │   drop files here              ││
│  │                                ││
│  │ ⓘ Captured output is real      ││
│  │   device data. It stays in     ││
│  │   this browser; library        ││
│  │   exports go through the guard.││
│  │                                ││
│  │ ── Live (later) ────────────── ││
│  │  Connect to gottp capture      ││
│  │  --serve on this machine       ││
│  │  (not built yet)               ││
└──┴────────────────────────────────┴┴───────────────────────────
```

The generated script for the example above would look like this (host as typed; nothing sent anywhere by the editor):

```sh
# gottp editor capture script: runs show commands over your own ssh.
host='edge-1'
out='capture-edge-1'; mkdir -p "$out"
ssh "$host" 'show version'        > "$out/show_version.txt"
ssh "$host" 'show ip arp'         > "$out/show_ip_arp.txt"
ssh "$host" 'show interface brief' > "$out/show_int_brief.txt"
echo "Import the files in $out into the editor (Capture → Import files)."
```

With `ControlMaster` in the user's SSH config, the three commands share one connection. A device that rejects exec requests needs the shell mode, which only `gottp capture` (later) handles; the panel says so.

## 10. Questions for the owner

1. **Is PR 5 wanted at all in this pass**, as the no-live-connection Capture panel above, or should #479 close with PRs 1–4 and capture move to its own issue?
2. **Do the target users have a relay or will they install a helper?** If neither, (e) is the end state; if a local `gottp` is normal for them, `gottp capture` and `--serve` are worth scheduling; a relay only matters if they already run one.
3. **Safari:** is "Safari users import files, no live capture" acceptable for the helper route?
4. **Capture bundle:** reuse the editor's Export JSON shape (`inputs` map), or a folder/zip of `<input>.txt` files, or both?

## 11. Sources

Primary sources and measurements:

- Chrome for Developers: [Direct Sockets in IWAs](https://developer.chrome.com/docs/iwa/direct-sockets), [Isolated Web Apps](https://developer.chrome.com/docs/iwa/introduction), [Local Network Access](https://developer.chrome.com/docs/modern-web-guidance/guides/security/local-network-access); blink-dev [Intent to Ship: Local network access restrictions](https://groups.google.com/a/chromium.org/g/blink-dev/c/cwu_RUmBpzY/m/hk8YuZDWHgAJ), [Intent to Ship: Direct Sockets](https://groups.google.com/a/chromium.org/g/blink-dev/c/5R0P_aYBWQI).
- [mozilla/standards-positions#431](https://github.com/mozilla/standards-positions/issues/431) (Direct Sockets: negative); [WebKit/standards-positions#184](https://github.com/WebKit/standards-positions/issues/184) (IWAs: no position).
- WebKit [bug 171934](https://bugs.webkit.org/show_bug.cgi?id=171934) (loopback treated as mixed content) and [bug 173161](https://bugs.webkit.org/show_bug.cgi?id=173161).
- Wisp protocol [v1](https://github.com/MercuryWorkshop/wisp-protocol/blob/main/protocol.md) and [v2](https://github.com/MercuryWorkshop/wisp-protocol/blob/v2/protocol.md); [novnc/websockify](https://github.com/novnc/websockify).
- [golang.org/x/crypto/ssh](https://pkg.go.dev/golang.org/x/crypto/ssh) v0.43.0 (`NewClientConn`, `InsecureAlgorithms`, `KeyboardInteractiveChallenge`), checked with `go doc` and the build spike in section 4.
- This repository on `origin/parser-library`: `editor/Makefile`, `editor/js/wasm-bridge.js`, `editor/js/app.js` (Export/Import `inputs` map), `editor/wasm/`, `docs/PARSER_LIBRARY.md` (the sample guard, the anonymizer, the editor), `docs/adr/0001-consumer-neutral-self-validating-parser.md`, `docs/adr/0003-shared-engine-boundary.md`.
- `curl -I https://roc-ops.github.io/gottp/` and `…/gottp.wasm` on 2026-12-03 (no COOP/COEP; wasm served gzip at 11,702,074 bytes).

Earlier unkernel research (local notes, 2026-11-30 to 2026-12-02, from the [pithings/unkernel](https://github.com/pithings/unkernel) source and spikes): the primer (backends, browser minimums, sizes, Wisp Origin allow-list), the IWA/Direct Sockets note, the spike results (kernel sizes, Tailscale and L2 relay), the remote-lab spike (SSH over Wisp from Chrome in 0.37 s, wisp-js destination scoping), and the field-kit thread (WebUSB serial adapters in the guest). Where those notes cite Chrome IWA platform availability, this document repeats them as unverified beyond the linked Chrome pages.
