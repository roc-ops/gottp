# multi-input-routing

An invented parser library for tests of gate 1's `input-routing` rule. Each
parser breaks the rule one way; every address is from a documentation range
and every host name is made up.

| Parser | Breaks the rule by |
|---|---|
| `routing-group-without-input` | a top-level data group with no `input=` |
| `routing-void-group-without-input` | a top-level void group with no `input=` |
| `routing-undeclared-input` | `input="clock"`, which the manifest doesn't declare |
| `routing-two-inputs` | `input="interfaces,version"`: more than one input |
| `routing-unread-input` | declaring `clock`, which no group reads |
| `routing-nested-input` | `input=` on a nested group, which TTP ignores |
| `routing-input-tag` | an `<input>` tag |

`show-version` is the single-command control: its `input="version"` names no
capture, so gate 1 gives an `allowlist` warning and an `unmatched-line`
failure, as before multi-input parsers, and no `input-routing` failure.

The library is arranged by command (ADR 0005); each parser is the command
of that name in `example-os/commands/`, listed in
`example-os/versions/1-2-3-a.yaml`.
