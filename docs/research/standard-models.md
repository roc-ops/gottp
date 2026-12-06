# Research: standard YANG models on gottp's YANG stack (#631)

Throwaway branch `research/standard-models`, cut from `parser-library`
at `c042e1fd`. It won't be merged.

**Question.** Can gottp's YANG stack load real standard YANG models and
validate RFC 7951 JSON against them? If not, what's missing?

**Verdict: it works, with gaps.**

- **Loading works on both paths.** The whole OpenConfig `release/models`
  tree loads in under a second: 220 modules and submodules, plus the 5
  IETF/IANA modules they import. That includes `openconfig-extensions`,
  the identities across modules and every XSD pattern. The IETF set
  (`ietf-interfaces` + `ietf-ip`) loads too.
- **IETF validation works today on the yangson port.** All 9 cases match
  what yangson 1.6.7 does.
- **OpenConfig validation doesn't work out of the box on either path.**
  - The yangson port is blocked by G1, G2 and G3. With G1 and G2 worked
    around, it matches yangson exactly. G3 is yangson's own behaviour.
  - The goyang validator, which `yang=` groups use, validates
    OpenConfig and IETF records correctly **when the records are shaped
    as TTP produces them**: bare member names, 64-bit numbers as
    numbers. It doesn't take raw RFC 7951 (G4, G5). It also doesn't
    enforce leafrefs (G7) or identityref `when`s (G3).

There are two validators in the tree, and the gaps differ between them:

| Path | Entry points | Input |
|---|---|---|
| **goyang validator** | `YANGModules` / `ParseWithValidation`, `yang.ModuleSet` + `yang.Validator` | the records of a `yang=` group at a schema path |
| **yangson port** | `yang.MakeYangsonLibrary` + `LoadYangsonModel` + `Cook` + `Validate` (`validate_yangson`) | a whole RFC 7951 instance document, with a content type |

## Upstream modules (pinned)

They aren't checked in. Fetch them with `docs/research/res631_fetch.sh
[dir]`.

- **OpenConfig:** https://github.com/openconfig/public at
  [`53327083bc4248f6c1ce0b93865ce7a233179788`](https://github.com/openconfig/public/tree/53327083bc4248f6c1ce0b93865ce7a233179788)
  - `openconfig-interfaces` 2026-10-05
  - `openconfig-if-ethernet` 2026-06-22 (the augment from another module)
  - `openconfig-extensions` 2025-01-02
  - `openconfig-types` 2026-08-13
  - `openconfig-yang-types` 2024-05-30
  - `openconfig-transport-types` 2026-10-27
  - `openconfig-platform-types` 2026-08-29
  - plus the whole `release/models` tree for the load-only stress test
- **IETF/IANA:** https://github.com/YangModels/yang at
  [`96d24d44daa1dc61760b5f352487c1bd5d90a6f1`](https://github.com/YangModels/yang/tree/96d24d44daa1dc61760b5f352487c1bd5d90a6f1)
  - `ietf-interfaces@2018-02-20`
  - `ietf-ip@2018-02-22`
  - `ietf-inet-types@2025-12-22`
  - `ietf-yang-types@2025-12-22`
  - `iana-if-type@2026-10-23`
  - `ietf-yang-metadata@2016-08-05`

The fetch script builds these folders:

| Folder | Contents |
|---|---|
| `oc-if` | `openconfig-interfaces` + `openconfig-if-ethernet` with their full import graph (10 files) |
| `ietf-ip` | `ietf-interfaces` + `ietf-ip` + types (5 files) |
| `oc-all` | the whole OpenConfig tree + IETF imports (225 files) |
| `oc-if-noposix` | `oc-if` with `oc-ext:posix-pattern` stripped (the G2 workaround) |

## Harness

- **`research_standard_models_test.go`** (root package): the OpenConfig
  and IETF documents and their cases, run on both paths. Also has
  `ParseWithValidation` with `YANGModules.Files` on a real template, the
  whole-tree load and the content-type split.
- **`research_standard_models_repro_test.go`**: a minimal repro per gap,
  on invented modules. These need no download.
- **`internal/yang/research_res631_patterns_test.go`**: checks that
  every XSD pattern in the loaded models translates on both paths.
- **`docs/research/res631_yangson_oracle.py`**: yangson 1.6.7 as the
  oracle. Run it on the cases the Go tests dump with `RES631_OUT`.

To run it:

```sh
sh docs/research/res631_fetch.sh /tmp/res631-upstream
RES631_DIR=/tmp/res631-upstream go test -count=1 -run Res631 -v . ./internal/yang
go test -count=1 -run Res631Repro -v .            # repros only, no download
# compare with yangson itself (in a venv with yangson==1.6.7)
RES631_OUT=/tmp/out RES631_DIR=/tmp/res631-upstream go test -run 'Res631(Yangson|Repro)' .
python -I docs/research/res631_yangson_oracle.py /tmp/out/*.json
```

The tests log what they find and don't fail. Each case's `-> OK` or
`-> MISMATCH` line compares the result with what a correct RFC 7950
validator should say.

The documents are invented. They use documentation addresses
(192.0.2.0/24, 2001:db8::/32) and the IANA documentation MAC block
00:00:5e:00:53:xx. They cover:

- module-qualified member names
- keyed lists, with missing and duplicate keys
- the config/state split
- 64-bit counters in RFC 7951 string form
- identities across modules
- an augment from another module, with its `when`
- leafref keys
- XSD patterns
- enums, ranges and mandatory leaves

## Results

### yangson port (`validate_yangson`)

**IETF (`ietf-ip`): 9/9 correct, identical to yangson.**

| Case | Result |
|---|---|
| good doc | valid |
| `ip` 192.0.2.300 | pattern error |
| prefix-length 33 | range error |
| bad enum | rejected |
| bad `date-and-time` | rejected |
| missing mandatory `discontinuity-time` | rejected |
| unqualified augment member `ipv4` | `RawMemberError` |
| non-identity `type` | rejected |

**OpenConfig (`oc-if`).** Out of the box, every case fails with
`RawMemberError: /openconfig-interfaces:interfaces` (G1).

With `openconfig-interfaces` forced to `implement` (the G1 workaround),
every case that touches `mac-address` fails with *"gottp can't decide what
yangson does here: the posix-pattern of the type of node mac-address"*
(G2).

With posix-pattern stripped as well, the port matches yangson on every
case. But every interface with the `openconfig-if-ethernet:ethernet`
augment is `member-not-allowed`, even when it is valid (G3). With the
augment removed:

| Case | Result |
|---|---|
| good doc | valid |
| leafref key mismatch | `instance-required` |
| unknown identity | not derived |
| bad enum | rejected |
| missing key | `list-key-missing` |
| duplicate key | `non-unique-key` |
| counter64 as a JSON number | `RawTypeError` |
| unknown member | `RawMemberError` |

Content types work and match yangson:

| Document | Content type | Result |
|---|---|---|
| full doc | `config` | `config member-not-allowed: state` |
| full doc | `nonconfig` | accepts the state members |
| config-only doc | `config` | valid |
| config-only doc | `all` | `missing-data: expected 'state'` |

**Parity check.** Across all 46 yangson-path cases, the port and
yangson 1.6.7 give the same result everywhere except the G2 cases.

### goyang validator (`yang=` groups, `ParseWithValidation`)

**With raw RFC 7951 records:**

- Every 64-bit leaf is an error: `counter64`, `timeticks64`, `gauge64`
  (G4).
- Every module-qualified member, such as `openconfig-if-ethernet:ethernet`
  or `ietf-ip:ipv4`, is *"not defined in YANG schema"*. It gets a warning
  and isn't validated (G5).

**With TTP-shaped records** (`RES631_TTP_SHAPE=1`):

- **IETF: 9/9 correct**, except that the unqualified `ipv4` is
  accepted. That's expected for the TTP shape.
- **OpenConfig is correct** for:
  - the good doc
  - mtu range
  - the mac-address XSD pattern (`posix-pattern` is fine here)
  - identities across modules: an unknown identity and an identity with
    the wrong base are both rejected
  - the bad enum
- **Lenient by design.** Missing and duplicate keys and unknown members
  are warnings, not errors, because the records are partial and spread
  across groups.
- **Not enforced:**
  - the augment's identityref `when` (G3)
  - leafref keys (G7)

**`ParseWithValidation` end to end** (`YANGModules.Files` = the 10
`oc-if` files, `yang="openconfig-interfaces:interfaces/interface"`):

- The modules load from files.
- Bad mtu, bad MAC and a non-identity `type` are all reported.
- The nested `ethernet/config` group is validated as the augment.
- Two problems remain:
  - A record with config but no state fails on the mandatory
    `state/admin-status`, `state/oper-status` and `state/type` (G9).
  - The error message doesn't say which `type` (G10).

**Features:** `YANGModules.Features` works. `nil` leaves `if-feature`
undecided, `[]` rejects the node, and `["m:fancy"]` accepts it. On the
yangson port, MakeYangsonLibrary lists every feature a module defines.

**Deviations:** the goyang validator applies them. `deviate replace`
range is enforced, and `not-supported` turns the node into an unknown
field, which gets a warning. The yangson port refuses them (G8).

## Gaps

Each repro is a test in `research_standard_models_repro_test.go`, on
invented modules.

### G1: OpenConfig modules are listed as import-only (yangson port)

`MakeYangsonLibrary`, a faithful port of TTP's `_make_library`, marks a
module `implement` only if a statement in `yangDataKeywords` sits at its
top. That list has no `uses`, and every OpenConfig model's only
top-level data is `uses <x>-top;`. Their data is therefore unknown:
`RawMemberError: /openconfig-interfaces:interfaces`. yangson behaves the
same with that library, and TTP has the same bug.

- **Repro:** `TestRes631ReproG1UsesOnlyTop`. Use `grouping top { container
  top {...} } uses top;` with `{"m:top":{"a":"x"}}`. It fails, and passes
  once `m` is forced to `implement`.
- **Fix:** add `uses` (and `choice`, `anydata`, `anyxml`) to the
  implement test. Or, for the binding feature, build the YANG library
  from the module list the user names, rather than guessing. This breaks
  parity with TTP's `_make_library`, so the fix belongs outside the
  `validate_yangson` parity surface.
- **Estimate:** ½ day.

### G2: `oc-ext:posix-pattern` makes the yangson port give up

goyang fills `YangType.POSIXPattern` from OpenConfig's extension, and
`makeType` (`internal/yang/yangson_types.go:110`) turns any POSIX
pattern into an `UnsupportedError` when a value is checked. yangson
ignores the extension and checks the XSD `pattern`, which the oracle
confirms. This hits the most common OpenConfig types: `mac-address`,
`ip-address`, `dotted-quad`, `hex-string` and `date-and-time`.

- **Repro:** `TestRes631ReproG2PosixPattern`. The port says *"can't
  decide"*. yangson says valid for the good value and a pattern error for
  the bad one.
- **Fix:** drop the refusal and check only `Pattern`. Add an oracle
  case.
- **Estimate:** ½ day.

### G3: an identityref compared to a prefixed literal in `when`

OpenConfig's augments say `when "oc-if:config/oc-if:type =
'ianaift:ethernetCsmacd'"`. The RFC 7951 value is
`iana-if-type:ethernetCsmacd`, which uses the module name, not the
prefix.

- **yangson and the port:** they compare strings, so the `when` is never
  true. Valid OpenConfig data with the ethernet, aggregate or ip augments
  is rejected (`member-not-allowed`). This is yangson's own behaviour, and
  the port copies it.
- **goyang validator:** it leaves the `when` undecided, so data that
  should be rejected, such as a loopback with an ethernet container, is
  accepted.
- **Repro:** `TestRes631ReproG3IdentityrefWhen`. The yangson path
  rejects both `eth` and `lo`. The goyang path accepts both.
- **Fix:** when one side of `=` or `!=` is an identityref node and the
  other a literal, resolve the literal's prefix in the `when`'s module
  context and compare the identities. Do this on both XPath evaluators.
  On the yangson path that's a deliberate break from yangson, so it sits
  outside the parity surface or behind an option.
- **Estimate:** 1–2 days.

### G4: 64-bit integers in RFC 7951 string form (goyang validator)

RFC 7951 §6.1 encodes int64, uint64 and decimal64 as JSON strings. The
validator rejects them: *"Field 'in-octets' has invalid type string,
expected counter64"*. This hits every OpenConfig and IETF counter.

- **Repro:** `TestRes631ReproG4G5RFC7951Encoding`.
- **Fix:** accept the string form for those types, either in an RFC 7951
  input mode or always.
- **Estimate:** ½ day.

### G5: module-qualified member names (goyang validator)

A member named `module:name`, which is how RFC 7951 names a node from
another module's augment, isn't looked up. It gets *"not defined in YANG
schema"* as a warning, and its subtree isn't validated. The bare name
works.

- **Repro:** the same test as G4: `a:extra = 300` on a `uint8` is
  missed.
- **Fix:** resolve a qualified member against the child whose module
  matches, and require the qualifier where RFC 7951 does, in RFC 7951
  mode.
- **Estimate:** 1 day.

### G7: leafrefs aren't checked (goyang validator)

OpenConfig list keys are `leafref`s to `../config/<key>`. A mismatch, as
in `name: x` with `config/name: y`, passes. The yangson port reports
`instance-required`.

- **Repro:** `TestRes631ReproG7Leafref`.
- **Fix:** check `require-instance` against the record's own data,
  for paths that stay inside the record. Paths that cross records can't
  be checked on partial records.
- **Estimate:** 1–2 days.

### G8: the yangson port refuses deviations

Any `deviation` gives *"module m-dev has a deviation statement, which
gottp's port of validate_yangson doesn't apply as yangson does"*.
yangson applies them: `deviate replace` and `not-supported` both work in
the oracle. Vendors ship deviation modules for OpenConfig, so this will
come up.

- **Repro:** `TestRes631ReproDeviation`.
- **Fix:** apply deviations to the yangson schema tree. goyang already
  parses them, and the goyang path uses them.
- **Estimate:** 2–3 days with oracle tests.

### G9: no config/state split on the goyang validator

Mandatory config-false leaves, like OpenConfig's `state/admin-status`,
`state/oper-status` and `state/type`, are required in every record. So a
template that parses only configuration fails. The RFC requires this for
a full datastore, but it doesn't fit show-command records. The yangson
port has content types (`config`/`nonconfig`).

- **Repro:** `TestRes631ParseWithValidationOpenConfig`, `bad-mtu` case.
- **Fix:** a content-type option on `YANGModules`, which skips the
  mandatory checks of `config false` (or `config true`) subtrees.
- **Estimate:** 1 day.

### G10 (minor): mandatory errors don't name the node path

*"Required field 'type' is missing in item 0"* doesn't say whether that
is `config/type` or `state/type`.

- **Fix:** include the relative path in the message.
- **Estimate:** ½ day.

*(G6 was first logged as "augment `when` not enforced on the goyang
path". The repro `TestRes631ReproG6AugmentWhen` shows that a plain
string `when` on an augment **is** enforced. The failure is G3.)*

## What did not fail

- **Unsupported statements:** none on load. goyang processed the whole
  OpenConfig tree, and the yangson port loaded it, with no
  `UnsupportedError` at load time.
- **XSD regex patterns:** all 50 distinct patterns in the OpenConfig
  tree's data-node types, and all 8 in the IETF set, translate on both
  paths (`TestRes631PatternsTranslate`).
- **`openconfig-extensions`:** goyang loads it. The extensions are
  ignored, except `posix-pattern` on the yangson port (G2).
- **Identities across modules:** derivation is checked on both paths,
  for example `iana-if-type:*` against `ietf-interfaces:interface-type`
  and `openconfig-if-ethernet:SPEED_*` against `ETHERNET_SPEED`.
- **Features:** these work on both paths, as described in Results.
- **Deviations:** these work on the goyang path. The yangson port
  doesn't support them (G8).

## Implications for #633 (standard-model binding)

- Raw RFC 7951 documents are best served by the yangson port once G1, G2
  and G8 are fixed (about 3–4 days), and with G3 handled. Most of the
  work is choosing where to break from yangson: G1 and G3 are bugs that
  yangson and TTP share.
- `yang=` groups on TTP-shaped records already work for OpenConfig and
  IETF models. They mainly need G9 (content type) to be useful on
  show-command output, plus G3 and G7 for full correctness. G4 and G5
  matter only if the goyang path is also to take RFC 7951 input.
- Model loading is not the bottleneck: the full OpenConfig tree loads in
  under a second.
