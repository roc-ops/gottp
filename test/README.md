# Compatibility Test Suite

This directory contains compatibility tests based on the original Python TTP test suite.

## Test Structure

Tests are organized to match the Python TTP test structure:

- `compatibility_test.go` - Basic parsing and structure tests
- `regexes_test.go` - Regex pattern matching tests
- `match_functions_test.go` - Match function tests
- `group_name_test.go` - Group name attribute tests
- `anonymous_group_test.go` - Anonymous group tests
- `extend_tag_test.go` - Template extension tests

## Behaviour tests of the public API

Package `test` is also where the behaviour tests of the root `gottp` package live: every test that uses only gottp's exported API (and, where it needs one, an `internal/` package) belongs here, not next to `gottp.go`. They cover parsing, macros and their limits, match and group functions, outputs, the source map, streaming, saving and loading, the Python-style `Parser`, and YANG validation, each in a file named for its subject (`macro_limits_test.go`, `parsestream_test.go`, `yang_cluster_test.go`, ...).

The root package keeps only the tests that need its unexported identifiers or its own directory, grouped by theme:

- `key_order_internal_test.go` - dict key order of results (`KeyOrder`)
- `sandbox_internal_test.go` - the Sandbox option, and the guard that every host access outside `internal/sandbox` goes through it
- `save_load_internal_test.go` - saving and loading compiled templates, Cerberus schemas included
- `template_internal_test.go` - match values, short tags, lookups, output `include=`, source map detail, and the `excel` formatter's import message (which needs a package that doesn't import `gottp/excel`; this one does)

A new test of the public API goes here. A test that needs an unexported identifier goes in the root file for its theme.

Test data these tests read by relative path is in `test/testdata/` (the YANG module `yang/t-ifs.yang`). `capture_output_test.go` holds `captureOutput`, shared with the root package's sandbox tests, which have their own copy.

Some of these tests also check their cases against Python TTP when `GOTTP_PYTHON` names a Python with TTP 0.10.1 installed (`GOTTP_YANGSON_PYTHON`, with yangson, for the YANG ones), and skip that check otherwise.

## Running Tests

```bash
# Run all compatibility tests
go test ./test -v

# Run specific test
go test ./test -v -run TestBasicParsing

# Run with detailed output
go test ./test -v -json
```

## Test Assets

Test assets (template files, data files) are stored in `test/assets/` directory, matching the structure of the original Python TTP tests.

## Status

Tests are being converted from Python TTP and validated against GoTTP. Some tests may need adjustments due to differences in result structure or implementation details.

