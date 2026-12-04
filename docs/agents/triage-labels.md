# Triage Labels

The skills speak in terms of five canonical triage roles. This file maps those roles to the actual label strings used in this repo's issue tracker.

| Label in mattpocock/skills | Label in our tracker | Meaning                                  |
| -------------------------- | -------------------- | ---------------------------------------- |
| `needs-triage`             | `needs-triage`       | Maintainer needs to evaluate this issue  |
| `needs-info`               | `needs-info`         | Waiting on reporter for more information |
| `ready-for-agent`          | `ready-for-agent`    | Fully specified, ready for an AFK agent  |
| `ready-for-human`          | `ready-for-human`    | Requires human implementation            |
| `wontfix`                  | `wontfix`            | Will not be actioned                     |

## Extra state: fixed on a branch

| Label in our tracker      | Meaning |
| ------------------------- | ------- |
| `fixed-on-parser-library` | The fix merged into the `parser-library` branch. The issue stays open until that branch merges into `main` |

GitHub only closes an issue when the PR that fixes it merges into the default branch, so a fix merged into `parser-library` leaves its issue open. When a PR into `parser-library` fully fixes an issue:

- add `fixed-on-parser-library` and remove the state role (`needs-triage`, `ready-for-agent`, …);
- comment naming the PR.

A partial fix doesn't get the label: comment with what's left and keep the state role. The PR that merges `parser-library` into `main` lists `Closes #N` for every labelled issue, so they all close with it. To see the open backlog without them, search `is:open -label:fixed-on-parser-library`.

When a skill mentions a role (e.g. "apply the AFK-ready triage label"), use the corresponding label string from this table.

Edit the "Label in our tracker" column to match whatever vocabulary you actually use.
