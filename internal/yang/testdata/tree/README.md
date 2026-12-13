# RFC 8340 tree goldens

Each `<name>.tree` is the tree gottp's `yang tree` prints for one module
(`TestTreeMatchesPyang` and `TestTreePath` in `../../tree_test.go` list them).

Every golden without `-path-` in its name is `pyang -f tree` output, byte for
byte (pyang 2.7.1):

    pyang -f tree -p <the module's folder> <module file> > <name>.tree

The `ex-tree-path-*` goldens are `pyang -f tree --tree-path <path>` output
with one documented difference: pyang prints every augment section of the
module whatever the path (and filters each section's nodes by the path's
second step), where gottp keeps an augment section only when the path starts
with its target, and filters under the target. `ex-tree-path-server`,
`-case` and `-input` are pyang's output with the augment section cut;
`-rpc` and `-augment` were written by hand to that rule.

`ex-tree*.yang` are invented for these tests: one module showing every shape
an RFC 8340 tree draws (choice and case, presence, keys, leafref, status,
if-feature, uses with refine, augments, actions, rpcs and notifications), a
submodule and an imported module.

`ex-tree-shapes*.yang` and `ex-tree-base@*.yang` (also invented) pin the
shapes the PR #883 review found: implicit cases in rpc input and output and
notifications, nodes from `uses` … `augment`, refines, `invert-match`, a
leaf-list's defaults, a notification inside a container, inherited `when`,
`if-feature` pruning, augment order across submodules (`-a`, `-b`, `-c`
include each other), and an import's `revision-date` (the module imports
`ex-tree-base` revision 2025-01-01, not the later 2025-03-01). Their goldens
(`ex-tree-shapes.tree`, `-a`, `-b`, `-c`) are pyang 2.7.1 output, byte for
byte; `-a`, `-b` and `-c` are the submodules' own trees.
