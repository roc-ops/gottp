# Network PII anonymizers: what exists and what gottp can reuse

Research for [roc-ops/gottp#436](https://github.com/roc-ops/gottp/issues/436) (map [#433](https://github.com/roc-ops/gottp/issues/433)). It feeds [#437](https://github.com/roc-ops/gottp/issues/437), "Sample guard and anonymizer rules".

Researched 2026-12-01. All example values below are invented, and they come from documentation ranges.

**Constraint behind every "reusable?" judgement:** gottp is a Go library that also compiles to WebAssembly for the browser editor. Its regex engine is Go's RE2 `regexp`: `internal/pattern/engine.go` imports `"regexp"`. RE2 has no lookbehind or lookahead. `github.com/dlclark/regexp2` appears in `go.mod` only as an indirect dependency. Python-only code can't be called from gottp. It can only be ported, so the licence and the regex dialect decide what's worth porting.

## TL;DR

1. **Netconan** ([intentionet/netconan](https://github.com/intentionet/netconan), Apache-2.0, Python ≥3.11, read at commit `0b05e94`, 2026-10-05) is the reference tool, but it was built for **configs**, not `show` output.
   - It anonymizes IPv4/IPv6 addresses (prefix-preserving), passwords and SNMP communities (RANCID-derived regexes), user-listed sensitive words, and user-listed AS numbers.
   - It has **no** detection for MACs, hostnames, domains, serials or free-text descriptions. Hostnames and descriptions are only caught if you list the words yourself.
   - None of its replacements keep column widths.
   - Its regexes use lookbehind and lookahead throughout, so they **can't be used as-is in Go**. They work in JS only after rewriting `(?P<name>…)` as `(?<name>…)`.
   - Worth porting: the password and community **rule list**, the "format-aware secret replacement" idea, the AS-number block mapping, the reserved-words list, and the prefix-preserving IP algorithm. All of these are small.
2. **Prefix-preserving IP schemes** keep subnet structure and are deterministic under a key. That makes them consistent across files and across runs.
   - **Go:** [`Yawning/cryptopan`](https://github.com/Yawning/cryptopan) implements Crypto-PAn (BSD-2-Clause, unmaintained since 2017). [`jedisct1/go-ipcrypt`](https://github.com/jedisct1/go-ipcrypt) implements ipcrypt-pfx (ISC, active, pure Go).
   - **JS:** [`ipcrypt-js`](https://github.com/jedisct1/ipcrypt-js) (ISC) and the npm package [`cryptopan`](https://www.npmjs.com/package/cryptopan).
   - Netconan uses its own MD5-per-bit variant. It isn't interoperable with Crypto-PAn.
   - **None of these schemes keep the string width of an IPv4 dotted quad.**
3. **Documentation ranges** are the safe *targets* for replacement values:
   - IPv4: RFC 5737, three /24s
   - IPv6: RFC 3849 `2001:db8::/32` and RFC 9637 `3fff::/20`
   - MAC: RFC 9542, `00-00-5E-00-53-00`…`FF` unicast
   - ASN: RFC 5398, 64496–64511 and 65536–65551
   - Domains: RFC 2606 / RFC 6761, `.example`, `example.com`, `.test`, `.invalid`

   They're too small to keep the structure of a real IPv4, MAC or ASN population. So you can't have both "obviously fake" and "structure-preserving" for those kinds.
4. **Recommendation for #437 (my inference, not taken from any source):**
   - Implement the anonymizer natively in Go, inside the shared engine, so the editor gets it through WASM.
   - Derive every replacement from one keyed PRF (HMAC-SHA-256 or AES), with a key that stays local to the library. That gives consistency across files and runs without exporting the table.
   - Use **width- and character-class-preserving** replacement for hostnames, serials, usernames and descriptions.
   - Use an **octet-wise, digit-count-preserving** IPv4 mapping when column width matters, and port Netconan's rule list for secrets and communities.
   - Use gottp's own parse output (SourceMap spans of variables) as the context signal that regex-only tools lack.

## 1. Netconan in detail

Source: the repo at commit `0b05e94`. File references are to `netconan/*.py`.

### What it covers

| Item | How | Flag |
|---|---|---|
| IPv4 / IPv6 | Prefix-preserving bit-wise mapping (`ip_anonymization.py`) | `--anonymize-ips` |
| Passwords, keys, SNMP communities | Line regexes taken from RANCID, plus extras (`default_pwd_regexes.py`, `sensitive_item_removal.py`) | `--anonymize-passwords` |
| Sensitive words (hostnames, site codes, company name) | User-supplied list, replaced wherever it appears, even inside larger tokens | `--sensitive-words` |
| AS numbers | User-supplied list, replaced wherever the number appears | `--as-numbers` |
| MACs, serials, hostnames (by detection), descriptions | **Not covered** | — |

The README's own example shows the effect of the sensitive-words list: the site codes in `route-map sea-to-lax` become `e69ceb-to-880ac2`.

### IP algorithm

`_BaseIpAnonymizer._anonymize_bits` walks the address bit by bit. For each bit it computes `flip = last bit of md5(salt + preceding_bits)` and outputs `bit XOR flip`. Results are memoized in a `bidict`, which is also how `deanonymize` works.

This is the prefix-preserving "canonical form" from Xu et al. 2001, which the Netconan README cites. Crypto-PAn uses the same construction with an AES-based PRF in place of MD5. Netconan therefore produces different output from Crypto-PAn for the same key.

Structure-keeping knobs:

- **IPv4 class prefixes and RFC 1918 prefixes** are preserved by default (`DEFAULT_PRESERVED_PREFIXES`). The anonymizer pre-seeds the cache so those leading bits map to themselves.
- **`--preserve-host-bits`** defaults to 8. The last N bits are kept so that /30 links and NAT pools still line up. As a consequence, the last octet is never anonymized by default.
- **`--preserve-prefixes`, `--preserve-addresses` and `--preserve-private-addresses`** cover specific prefixes and addresses.
- **Masks are left alone** (`_is_mask`: at most one 1/0 transition). That covers both `255.255.255.0` and wildcard masks like `0.0.0.255`.
- **Leading zeros are dropped**, not read as octal (`make_addr`).
- **`--dump-ip-map`** writes the original→anonymized table.
- **`--undo`** reverses the IP anonymization given the salt.

### Secrets

`default_pwd_line_regexes` is a list of `(regex, capture_group_index)` rules. Examples:

- `(?P<prefix>username( \S+)+ (password|secret)( \d| sha512)? )(\S+)`
- `(?P<prefix>(tacacs|radius)-server (\S+ )*key( \d)? )(\S+)`
- `(?P<prefix>(snmp-server (\S+ )*community)( [08])? )(\S+)`

An index of `None` means "drop the whole line". The list covers Cisco IOS/NX-OS/ASA-style and some Junos syntax. The file's own TODOs say the Junos rules are incomplete and untested.

`_anonymize_value` detects the value's format and emits a replacement **in the same format**, so the line still parses on a device:

- Cisco type 7
- `$1$` md5-crypt, keeping the salt length
- `$6$` sha512-crypt
- Juniper `$9$` (a port of the Perl Crypt-Juniper module)
- Pure hex
- Pure numeric
- Plain text, which becomes `netconanRemovedN`

The password lookup is a per-run dict with a counter. That makes it consistent across files within a single run, **but not across runs**.

### Consistency and width

- **Consistency:** IP addresses, sensitive words (first 6 hex chars of `md5(salt+word)`) and AS numbers are all derived from the salt. Re-running with the same `--salt` gives the same output across files and runs. Without a salt, a random salt is generated and logged.
- **AS numbers:** `md5(salt+asn) mod blocksize` within the same block (0–64511, 64512–65535, 65536–4199999999, 4200000000+). Private stays private and 2-byte stays 2-byte, but it is not injective (collisions are possible) and the digit count is not kept.
- **Width:** none of the replacements keep width. For example, `192.0.2.7` can become a 13-character address. Sensitive words become 6 characters. Passwords become `netconanRemovedN`. That's fine for configs, but it shifts columns in tabular `show` output.

### Reuse and licence

- **Netconan code:** Apache-2.0, with a `NOTICE` file. Porting the logic or data into Go is allowed, provided the licence and `NOTICE` attribution are kept.
- **`default_pwd_regexes.py`:** carries the **RANCID** copyright notice, a BSD-style licence with attribution and no-endorsement clauses. Any port must reproduce that notice.
- **`utils/juniper_secrets.py`:** derived from Perl **Crypt-Juniper** under the **Artistic License**. The repo includes `LICENSE.email` documenting the author's permission. Treat it separately. gottp probably doesn't need to re-encrypt `$9$` values anyway: a placeholder of the same shape is enough for parsing.
- **`default_reserved_words.py`:** about 5.6k config keywords that must never be replaced. This is plain data and easy to port.
- **Regex dialect:**
  - **Python and JS:** the patterns lean on `(?<=…)` lookbehind (including alternation inside it: `(?:(?<=^)|(?<=[^a-zA-Z0-9.]))`) and on `(?=…)` lookahead. JS (ES2018+) supports both but needs `(?<name>…)` in place of `(?P<name>…)`.
  - **Go:** **RE2 supports neither lookaround**, so each rule needs a mechanical rewrite. Turn the lookbehind into a consumed boundary group (`(?:^|[^a-zA-Z0-9.])`) and splice the replacement at the submatch index. The `(prefix)(secret)` shape of the password rules ports almost unchanged, because they already capture the prefix as a group.
- **Packaging:** there's no Go or JS port of Netconan. The PyPI package needs `bidict`, `configargparse` and `passlib`, and can't run inside gottp's WASM.

## 2. Prefix-preserving IP schemes

**The property:** if two inputs share a k-bit prefix, their outputs share a k-bit prefix, and the mapping is one-to-one. Subnets stay subnets, and the same key gives the same mapping across files and runs ([ipcrypt draft §6.2.3](https://www.ietf.org/archive/id/draft-denis-ipcrypt-14.html)).

| Scheme | Implementations | Licence | Notes |
|---|---|---|---|
| Crypto-PAn (Xu, Fan, Ammar, Moon, ICNP 2002) | Go: [`Yawning/cryptopan`](https://github.com/Yawning/cryptopan) (`New(key)`, `Anonymize(net.IP)`, last push 2017). JS: npm [`cryptopan`](https://www.npmjs.com/package/cryptopan) 0.3.1 (byte buffers, not strings). Python: yacryptopan, pycryptopan | BSD-2-Clause (Yawning) | AES-based PRF. 32-byte key (AES key plus pad). The Go package is small and dependency-free, but dormant. |
| ipcrypt-pfx ([draft-denis-ipcrypt-14](https://datatracker.ietf.org/doc/draft-denis-ipcrypt/), individual Informational I-D, 2026-08-24, no RFC yet) | Go: [`jedisct1/go-ipcrypt`](https://github.com/jedisct1/go-ipcrypt) (`EncryptIPPfx`/`DecryptIPPfx`, `NewPfxCipher`, go 1.20, active 2026-09). JS: [`jedisct1/ipcrypt-js`](https://github.com/jedisct1/ipcrypt-js) (`prefixPreserving.encrypt(ipString, key)`). Many other languages ([ipcrypt-std.github.io](https://ipcrypt-std.github.io/)) | ISC (both) | 32-byte key split into two AES-128 keys whose XOR is the PRF (sum of permutations). The draft says it "improves upon earlier designs such as CRYPTO-Pan". IPv4 is processed as IPv4-mapped IPv6 starting at bit 96, so the output stays IPv4. Test vectors exist. The two key halves MUST differ. |
| Netconan bit-wise MD5 | Python only | Apache-2.0 | Same structure as above, with an MD5 PRF. Adds the class/RFC 1918 pre-seeding and host-bit preservation described in §1. |

Caveats for gottp:

- **Structure leaks by design.** The ipcrypt draft says pfx "intentionally reveals network structure", and deterministic schemes reveal repetition. For bug-report samples that's acceptable; it's the point.
- **Output can be a real, routable address that belongs to someone else.** Netconan accepts this, keeping only class and RFC 1918 membership. A reviewer can't tell anonymized from real by looking.
- **Width isn't kept.** `10.0.0.1` (8 characters) can map to `10.213.147.1` (12 characters).
- **WASM:** Go's `crypto/aes` and `crypto/hmac` are pure Go and compile to WASM, so either Go package (or a 50-line in-tree version) works in the editor. A JS port is only needed if the anonymizer has to run outside the Go engine, and the map's shared-engine note says it shouldn't.

## 3. Documentation ranges (replacement targets)

All checked against the RFC text on rfc-editor.org.

| Kind | Reserved range | Size | Source |
|---|---|---|---|
| IPv4 | `192.0.2.0/24` (TEST-NET-1), `198.51.100.0/24` (TEST-NET-2), `203.0.113.0/24` (TEST-NET-3) | 768 addresses | [RFC 5737](https://www.rfc-editor.org/rfc/rfc5737) |
| IPv6 | `2001:db8::/32` | 2^96 | [RFC 3849](https://www.rfc-editor.org/rfc/rfc3849) |
| IPv6 | `3fff::/20` | 2^108 | [RFC 9637](https://www.rfc-editor.org/rfc/rfc9637) |
| MAC (EUI-48) | `00-00-5E-00-53-00`…`00-00-5E-00-53-FF` unicast, `01-00-5E-90-10-00`…`FF` multicast | 256 each | [RFC 9542](https://www.rfc-editor.org/rfc/rfc9542) (obsoletes RFC 7042, same values) |
| ASN | 64496–64511 (16-bit), 65536–65551 (32-bit) | 16 each | [RFC 5398](https://www.rfc-editor.org/rfc/rfc5398) |
| DNS names | `.test`, `.example`, `.invalid`, `.localhost`; `example.com/.net/.org` | unlimited | [RFC 2606](https://www.rfc-editor.org/rfc/rfc2606), [RFC 6761](https://www.rfc-editor.org/rfc/rfc6761) |

Implications (my inference):

- **IPv6:** mapping into `2001:db8::/32` while keeping the low 96 bits prefix-preserved is both obviously fake and structure-preserving. Mapping into `3fff::/20` keeps 108 bits. Width can still change, because zero-compression differs.
- **IPv4:** 768 addresses in three unrelated /24s can't hold a real network's prefix tree. Choose per sample:
  - **(a)** Doc ranges with sequential allocation. Obviously fake, keeps equality, and keeps last-octet adjacency within one /24, but loses the wider structure.
  - **(b)** Prefix-preserving keyed mapping. Keeps structure, but the output looks real.

  A guard that later re-scans anonymized samples needs (a), or a recorded allowlist of mapped values, to avoid re-flagging its own output.
- **MAC:** the 256-address doc block only fits small samples. A width-preserving alternative is to keep the separator format and case, and set the first octet's locally-administered bit (a `x2/x6/xA/xE` first nibble pair) with keyed-random remaining bytes. Locally-administered addresses are never vendor-assigned. That's an IEEE fact, also described in RFC 9542 §2. Optionally keep the OUI when the vendor matters for parsing.
- **ASN:** 16 values per class. Netconan's block-preserving hash, or a digit-count-preserving keyed mapping, is more practical.

## 4. Other tools seen (low trust, prior art only)

These come from a web search. They're small, recent or single-author projects. I read their READMEs as summarized by search, not their code. They're useful as feature checklists, not as dependencies.

| Tool | Lang / licence | Relevant idea |
|---|---|---|
| [nathanbent/ConfigHelper](https://github.com/nathanbent/ConfigHelper) | JS, MIT, 0 stars | Handles `show` output. Its description claims consistent **same-length** placeholders for hostnames, usernames, descriptions, VLAN names, IPs, MACs and serials "so tables still line up". It also claims a **re-parse check**: the result must parse to the same ports and VLANs. That's the same idea as #433's self-check. |
| [felicerosella/topomask](https://github.com/felicerosella/topomask) | Apache-2.0 | Reversible and topology-preserving: same /24 maps to same fake /24, and the last octet is kept. Hostnames are replaced per dash-separated piece. The MAC OUI is kept. The mapping is kept locally. |
| [manuelveronesi/netblur](https://github.com/manuelveronesi/netblur) | Python, Apache-2.0 | Multi-vendor secrets, plus an optional "personal" pass over names, usernames, hostnames, domains, public IPs and MACs, with `--restore`. |
| [HariSekhon/DevOps-Python-tools `anonymize.py`](https://github.com/HariSekhon/DevOps-Python-tools/blob/master/anonymize.py) | Python, MIT | General log scrubber with regexes for hostnames, domains, MACs (including Cisco `xxxx.xxxx.xxxx`), Kerberos principals, etc. It uses placeholders, not consistent mappings. |
| [microsoft/presidio](https://github.com/microsoft/presidio) | Python, MIT | General PII detection: NER plus regex recognizers, with an IP recognizer. The only family here aimed at free text such as person names in descriptions. Its dependencies (spaCy models) rule it out for Go or WASM. |

## 5. Per-item comparison

"Width" means the replacement has the same character length as the original. "Consistent" means the same input gives the same output across files, and across runs with the same key.

| Item | Netconan | Prefix-preserving (Crypto-PAn / pfx) | Doc ranges | Width-preserving option (for gottp) |
|---|---|---|---|---|
| IPv4 | Prefix-preserving, consistent with salt, width **no** | Consistent, width **no** | Consistent only via a table, width **no** | Octet-wise keyed permutation within the same digit-count class (0–9, 10–99, 100–255), conditioned on the preceding octets. Keeps /8, /16 and /24 boundaries and width, but not sub-octet prefixes. Preserving the last octet, as Netconan does by default, covers /30 links. *Inference; no existing tool found.* |
| IPv6 | Prefix-preserving, width **no** | Same | `2001:db8::/32` keeps the low 96 bits | Hard, because `::` compression changes length. Per-hextet replacement with the same digit count is possible when the original isn't compressed. |
| MAC | — | — | 256 addresses | Keep the separator, grouping and case; use a locally-administered first octet or keep the OUI; keyed bytes. Always same width. |
| Hostname / domain | Only if listed; 6-hex replacement | — | `.example` / `.test` (width **no**) | Character-class-preserving (letter→letter, digit→digit, punctuation kept, case kept), done per label or dash-piece. |
| ASN | Listed only; block-preserving hash, not injective | — | 32 values | Keyed mapping within the same digit count and same private/public block, collision-checked through the table |
| Secrets / communities / keys | RANCID rules plus format-aware hash, consistent per run | — | — | Port the rules, and replace with a same-length filler of the same character class. These values never need reversing. |
| Usernames | Only via the `username … password` rule (the password is replaced, the name is not) | — | — | Context rule (the token after `username`, plus SourceMap variables) with character-class replacement |
| Serials | — | — | — | Character-class-preserving replacement, which keeps length and the letter/digit pattern that templates often match |
| Free-text descriptions | Only listed words | — | — | No reliable detector exists outside NER (Presidio). Use context instead: `description …` lines and variables whose names or roles mark them as descriptions get whole-span character-class replacement, or are blocked for manual review. |

## 6. Implications for #437 (inference, to be grilled there)

1. **Build it in Go and port selectively.** There's nothing to link against except the Go IP packages. Netconan is the best rule source; port its secret and community rules with RANCID and Apache attribution (for example `internal/anonymize/NOTICE`). The rules need rewriting for RE2.
2. **Use one keyed PRF per library.** For example, HMAC-SHA-256 with a per-kind info string, which is the same HKDF idea the ipcrypt draft recommends for separate variants. That gives consistency across files and runs without exporting a table. Still keep the local table: it's needed for reversal, for collision checks on character-class mappings (which aren't injective by construction), and for the guard's "already anonymized" allowlist.
3. **Default to keeping width.** gottp templates often match fixed-width `show` tables. Netconan-style replacements can shift columns and break the self-check for reasons that have nothing to do with privacy.
4. **Use the parse as the detector's context.** Regex-only tools can't tell a hostname from a keyword, which is why Netconan needs a 5.6k reserved-word list. gottp can parse the sample with its template and use SourceMap variable spans and names (hostname, description, serial, …) to choose a replacement kind. Regex detection then remains the guard's fallback for unparsed text.
5. **Make the self-check mapping-aware.** Anonymized sample → parse → compare with the expected output after the same mapping. Because the mapping is per value, not per position, applying it to the expected JSON is straightforward for whole-value fields. Fields that contain a replaced substring need the same substring mapping applied.

## Sources

- Netconan repo, commit `0b05e94`: `README.rst`, `pyproject.toml`, `LICENSE`, `NOTICE`, `LICENSE.email`, `netconan/ip_anonymization.py`, `netconan/sensitive_item_removal.py`, `netconan/default_pwd_regexes.py`, `netconan/utils/juniper_secrets.py`, `netconan/default_reserved_words.py`, `netconan/netconan.py`, `netconan/anonymize_files.py`. https://github.com/intentionet/netconan
- J. Xu, J. Fan, M. Ammar, S. Moon, prefix-preserving IP anonymization (IMW 2001; ICNP 2002), as cited by the Netconan README.
- draft-denis-ipcrypt-14: https://datatracker.ietf.org/doc/draft-denis-ipcrypt/ and https://www.ietf.org/archive/id/draft-denis-ipcrypt-14.html
- go-ipcrypt (README and LICENSE, ISC): https://github.com/jedisct1/go-ipcrypt. ipcrypt-js (ISC): https://github.com/jedisct1/ipcrypt-js. Project site: https://ipcrypt-std.github.io/
- Yawning/cryptopan (BSD-2-Clause): https://github.com/Yawning/cryptopan and https://pkg.go.dev/github.com/Yawning/cryptopan
- npm cryptopan: https://www.npmjs.com/package/cryptopan
- RFC 5737, RFC 3849, RFC 9637, RFC 9542 (obsoletes RFC 7042), RFC 5398, RFC 2606, RFC 6761, all at https://www.rfc-editor.org/
- gottp: `internal/pattern/engine.go` (RE2 `regexp`; `PatternIP`, `PatternIPV6`, `PatternMAC`), `go.mod`
- §4 tools: GitHub repo metadata via `gh api` (licence, language, stars); feature claims come from their READMEs as surfaced by web search and were not verified in code.
