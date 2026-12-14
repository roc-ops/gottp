#!/usr/bin/env bash
# govulncheck.sh runs govulncheck on the packages of the module in the
# current directory and fails on a reachable known vulnerability (one the
# module's code calls) that .github/govulncheck-allow.txt doesn't list.
#
#   .github/scripts/govulncheck.sh [PATTERN...]   (default ./...)
#
# govulncheck must be on PATH. The standard library is checked at the
# version of the go command that runs it: run it with the Go the binaries
# are built with.
#
# Each line of the allow file is an OSV ID (GO-YYYY-NNNN) and, after it, why
# it's allowed; # starts a comment. An allowed ID still found is reported as
# a warning; those this scan doesn't find are listed in a notice, so an
# entry fixed in both modules can be removed.
set -euo pipefail

top="$(git rev-parse --show-toplevel)"
allowfile="$top/.github/govulncheck-allow.txt"
[[ $# -gt 0 ]] || set -- ./...

json="$(mktemp)"
trap 'rm -f "$json"' EXIT

# -format json exits 0 with findings; a scan that fails exits non-zero.
govulncheck -format json "$@" >"$json"

# Reachable: a finding whose trace starts at a function (a symbol-level
# finding). Findings at package or module level aren't called.
reachable="$(jq -r 'select(.finding) | .finding | select(.trace[0].function) | .osv' "$json" | sort -u)"
allowed=""
if [[ -f "$allowfile" ]]; then
	allowed="$(sed -e 's/#.*//' "$allowfile" | awk 'NF { print $1 }' | sort -u)"
fi

# A report for the log: each reachable vulnerability, the version found and
# fixed, and one call path from this module's code.
jq -rs '
  [.[] | select(.finding) | .finding | select(.trace[0].function)] |
  group_by(.osv)[] | .[0] |
  "\(.osv)  \(.trace[0].module)@\(.trace[0].version // "?")  fixed: \(.fixed_version // "none")\n    " +
  ([.trace | reverse[] | "\(.package).\(if .receiver then .receiver + "." else "" end)\(.function)"] | join(" -> "))
' "$json"

failed=0
for id in $reachable; do
	summary="$(jq -r --arg id "$id" 'select(.osv) | .osv | select(.id == $id) | .summary' "$json" | head -n 1)"
	if grep -qxF "$id" <<<"$allowed"; then
		echo "::warning title=govulncheck::$id is reachable but allowed in .github/govulncheck-allow.txt: $summary"
	else
		echo "::error title=govulncheck::$id is reachable: $summary (https://pkg.go.dev/vuln/$id)"
		failed=1
	fi
done
# Allowed IDs this scan didn't find: fixed, or in the other module only.
unused="$(comm -23 <(printf '%s\n' $allowed) <(printf '%s\n' $reachable) | grep . | tr '\n' ' ' || true)"
if [[ -n "$unused" ]]; then
	echo "::notice title=govulncheck::allowed in .github/govulncheck-allow.txt but not found in this scan (fixed, or another module's): $unused"
fi

if [[ $failed -ne 0 ]]; then
	echo "Reachable vulnerabilities: fix them (upgrade the module or the Go version), or list each in .github/govulncheck-allow.txt with the reason." >&2
	exit 1
fi
echo "No reachable vulnerabilities beyond the allowed ones."
