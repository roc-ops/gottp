# Python TTP Comparison Test Suite

This directory contains comprehensive comparison tests that validate GoTTP output matches Python TTP output for all features.

## Overview

The comparison test suite:
- Executes both Python TTP and GoTTP with the same templates and data
- Normalizes results to JSON for comparison
- Validates that outputs match exactly (with known exceptions)
- Covers match functions, group functions, input loaders, output formatters, lookups, macros and template structure
- Includes performance benchmarks comparing GoTTP vs Python TTP

The suite checks GoTTP against the documented TTP features. The wider compliance measure is
`test/ttpsuite` (TTP's own test suite and the issue repros); see [its README](../ttpsuite/README.md).

## Test Status

`go test` prints no totals. To count results, run the suite verbosely and count the top-level lines:

```bash
GOTTP_PYTHON=/path/to/venv/bin/python go test ./test/comparison -v -count=1 > cmp.log
grep -c '^--- PASS' cmp.log; grep -c '^--- SKIP' cmp.log; grep -c '^--- FAIL' cmp.log
```

On main before the v0.1.14 release (commit 422fc14) this gave 118 passed, 14 skipped and 0 failed
top-level tests (320 passed and 16 skipped counting subtests). The skipped tests need an external
library, database or network (the file, directory, URL and database loaders, the YAML, table,
tabulate, Excel, Jinja2 and N2G formatters), or cover a known difference (group `validate`,
group function attributes, JavaScript macros, the text loader).

## Prerequisites

1. **Python 3.12** (what CI uses) with the pinned Python TTP from `requirements.txt` (currently `ttp==0.10.1`)
   ```bash
   python3 -m venv .venv-ttp
   .venv-ttp/bin/pip install -r test/comparison/requirements.txt
   export GOTTP_PYTHON="$PWD/.venv-ttp/bin/python"   # default: python3 on PATH
   ```
   The suite checks the installed version and **fails** if Python TTP is missing or a different
   version. To skip the comparison tests on purpose, set `GOTTP_SKIP_PYTHON_TTP=1`.

2. **Go** (version from `go.mod`) with GoTTP built
   ```bash
   go build ./...
   ```

## Running Tests

### Run All Comparison Tests
```bash
go test ./test/comparison -v
```

### Run Specific Test Category
```bash
# Match functions only
go test ./test/comparison -v -run TestMatchFunction

# Group functions only
go test ./test/comparison -v -run TestGroupFunction

# Input loaders only
go test ./test/comparison -v -run TestInputLoader

# Output formatters only
go test ./test/comparison -v -run TestOutputFormatter
```

### Run Individual Test
```bash
go test ./test/comparison -v -run TestMatchFunctionString
```

## Test Structure

### Core Components

- **`python_runner.py`**: Python script that executes TTP and outputs normalized JSON
- **`comparison_test.go`**: Core comparison utilities (runPythonTTP, runGoTTP, normalizeJSON, compareResults)

### Test Files

- **`match_functions_test.go`**, **`match_functions_docs_test.go`**, **`match_patterns_test.go`**, **`match_indicators_test.go`**, **`type_methods_test.go`**: match variables
- **`group_functions_test.go`**, **`groups_functions_comprehensive_test.go`**, **`groups_attributes_test.go`**: group functions and attributes
- **`input_loaders_test.go`**, **`inputs_attributes_test.go`**: inputs
- **`output_formatters_test.go`**, **`outputs_formatters_docs_test.go`**, **`output_macros_test.go`**: outputs
- **`lookups_test.go`**, **`lookups_comprehensive_test.go`**: lookup tables
- **`macros_test.go`**: macros (Starlark and JavaScript; Python macros don't build, #104)
- **`templates_test.go`**, **`results_structure_test.go`**, **`template_variables_comprehensive_test.go`**, **`writing_templates_test.go`**, **`toplevel_text_test.go`**: template structure, results and variables
- **`*_bench_test.go`**, **`performance_test.go`**, **`streaming_*_test.go`**, **`prod_baseline_test.go`**: benchmarks and memory checks

### Fixtures

Test fixtures (templates and data files) are organized in the `fixtures/` directory:
- `fixtures/match_functions/` - Templates and data for match function tests
- `fixtures/group_functions/` - Templates and data for group function tests
- `fixtures/input_loaders/` - Data files for input loader tests
- `fixtures/output_formatters/` - Templates for output formatter tests

## How It Works

1. **Test Execution**: Each test calls `RunComparison()` which:
   - Runs Python TTP via subprocess using `python_runner.py`
   - Runs GoTTP using the Go API
   - Normalizes both results to JSON
   - Compares results for exact match

2. **Normalization**: Results are normalized to handle:
   - Key ordering differences (sorted alphabetically)
   - Float precision differences (rounded to 6 decimal places)
   - Type differences (normalized to consistent types)

3. **Comparison**: Deep equality check with detailed diff output on failure

## Known Differences

Some features may have known differences or require external dependencies. See [KNOWN_DIFFERENCES.md](./KNOWN_DIFFERENCES.md) for details.

Tests for these features are automatically skipped:
- GeoIP lookup (requires external database)
- Database loaders (requires database setup)
- URL loader (requires network access)

## Adding New Tests

To add a new comparison test:

1. Add test case to appropriate test file (or create new file)
2. Use `RunComparison()` helper function:
   ```go
   RunComparison(t, "test_name", template, data, vars, lookups)
   ```
3. For file-based tests, use `RunComparisonWithFile()`:
   ```go
   RunComparisonWithFile(t, "test_name", templateFile, dataFile, vars, lookups)
   ```

## Troubleshooting

### Python TTP Not Found
If the suite fails with Python TTP missing or the wrong version:
- Install the pinned version: `pip install -r test/comparison/requirements.txt` (in a virtualenv)
- Point the suite at it: `export GOTTP_PYTHON=/path/to/venv/bin/python`
- Verify: `"$GOTTP_PYTHON" -c "import importlib.metadata as m; print(m.version('ttp'))"` should print `0.10.1`

### Test Failures
If a test fails:
1. Check the diff output to see what differs
2. Verify it's not a known difference (see KNOWN_DIFFERENCES.md)
3. Check if normalization needs adjustment
4. Verify both Python TTP and GoTTP are using the same template/data

### Performance
Tests may be slow due to subprocess execution. For faster iteration:
- Run specific tests instead of full suite
- Consider caching Python TTP results for unchanged templates

### Performance Comparison
The test suite includes a performance comparison test that benchmarks GoTTP against Python TTP:

```bash
go test ./test/comparison -v -run TestPerformanceComparison
```

It prints the timings for each engine. Earlier runs showed GoTTP about 13x faster to compile and
18x faster to parse, but those figures predate the v0.1.14 refactors; run the test for current numbers.

## CI/CD Integration

These tests can be integrated into CI/CD pipelines:
- Install Python 3.12 and `test/comparison/requirements.txt` in the CI environment
- Run tests as part of PR validation
- Fail build if comparison tests fail (unless known differences)

## Contributing

When adding new features to GoTTP:
1. Add corresponding comparison tests
2. Ensure tests pass against Python TTP
3. Document any differences in KNOWN_DIFFERENCES.md, and in `docs/source/Differences from Python TTP.rst`
4. Update this README if test structure changes

