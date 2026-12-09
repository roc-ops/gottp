#!/usr/bin/env bash
# release-sum.sh checks, before tagging, that `go install
# github.com/roc-ops/gottp/cmd/gottp@VERSION` will work from COMMIT.
#
#   .github/scripts/release-sum.sh VERSION [COMMIT] [--fix]
#
# cmd/gottp requires github.com/roc-ops/gottp VERSION, so cmd/gottp/go.sum
# must hold the hash of the root module as it will be at the tag. The root
# module's zip leaves out the nested modules (cmd/gottp, editor/wasm), so the
# hash doesn't depend on cmd/gottp/go.sum and can be computed before tagging.
#
# The script clones this repository into a temporary directory, tags COMMIT
# (default HEAD) there as VERSION and cmd/gottp/VERSION, and has the go
# command fetch the root module from that clone exactly as it fetches from
# GitHub (git, GOPROXY=direct for this module only). It then:
#   - compares the hashes with cmd/gottp/go.sum at COMMIT (with --fix, which
#     needs COMMIT to be HEAD, runs go mod tidy in the working tree's
#     cmd/gottp instead, against the tagged clone: commit the result and run
#     the script again on the new commit);
#   - runs `go install github.com/roc-ops/gottp/cmd/gottp@VERSION` and checks
#     that `gottp version` reports VERSION.
# Nothing is pushed, and your module cache isn't touched (a temporary one is
# used; third-party modules are read from your cache where present).
set -euo pipefail

usage() { echo "usage: $0 VERSION [COMMIT] [--fix]" >&2; exit 2; }
fix=0
args=()
for a in "$@"; do
	case "$a" in
	--fix) fix=1 ;;
	-*) usage ;;
	*) args+=("$a") ;;
	esac
done
[[ ${#args[@]} -ge 1 && ${#args[@]} -le 2 ]] || usage
version="${args[0]}"
commit="${args[1]:-HEAD}"
[[ "$version" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "VERSION must be vX.Y.Z, got $version" >&2; exit 2; }

mod=github.com/roc-ops/gottp
top="$(git rev-parse --show-toplevel)"
rev="$(git -C "$top" rev-parse --verify "$commit^{commit}")"
if [[ $fix -eq 1 && "$rev" != "$(git -C "$top" rev-parse HEAD)" ]]; then
	echo "--fix writes cmd/gottp/go.sum in the working tree, which is at $(git -C "$top" rev-parse --short HEAD), not ${rev:0:12}: check out $commit first" >&2
	exit 2
fi

tmp="$(mktemp -d)"
cleanup() { chmod -R u+w "$tmp" 2>/dev/null || true; rm -rf "$tmp"; }
trap cleanup EXIT

git clone --quiet --bare --no-local "$top" "$tmp/gottp.git"
git -C "$tmp/gottp.git" tag -f "$version" "$rev" >/dev/null
git -C "$tmp/gottp.git" tag -f "cmd/gottp/$version" "$rev" >/dev/null

# The go command fetches $mod with git from https://$mod; point that URL at
# the clone.
cat >"$tmp/gitconfig" <<CFG
[url "file://$tmp/gottp.git"]
	insteadOf = https://$mod
CFG

cache="$(go env GOMODCACHE)/cache/download"
export GIT_CONFIG_GLOBAL="$tmp/gitconfig"
export GIT_ALLOW_PROTOCOL=file
export GOPRIVATE="$mod" # direct (git) and no checksum database for $mod only
proxy="$(go env GOPROXY)"
if [[ -d "$cache" ]]; then proxy="file://$cache,$proxy"; fi
export GOPROXY="$proxy"
export GOMODCACHE="$tmp/modcache"
export GOBIN="$tmp/bin"
export GOFLAGS=-modcacherw
export GOWORK=off
export GOTOOLCHAIN="${GOTOOLCHAIN:-auto}"
unset GONOSUMDB GONOPROXY GOINSECURE

info="$(cd "$tmp" && go mod download -json "$mod@$version")" || { echo "$info" >&2; exit 1; }
sum="$(sed -n 's/^[[:space:]]*"Sum": "\(.*\)",*$/\1/p' <<<"$info")"
gomodsum="$(sed -n 's/^[[:space:]]*"GoModSum": "\(.*\)",*$/\1/p' <<<"$info")"
[[ -n "$sum" && -n "$gomodsum" ]] || { echo "go mod download gave no hashes:" >&2; echo "$info" >&2; exit 1; }
want="$mod $version $sum
$mod $version/go.mod $gomodsum"
echo "Root module $mod@$version at ${rev:0:12}:"
echo "$want" | sed 's/^/  /'

have="$(git -C "$top" show "$rev:cmd/gottp/go.sum" | grep -E "^$mod $version(/go.mod)? " || true)"
if [[ "$have" != "$want" ]]; then
	if [[ $fix -eq 1 ]]; then
		# go mod tidy, in this environment, fetches the root module from the
		# clone and writes go.sum as the go command does. It refuses a stale
		# hash, so the old lines go first.
		f="$top/cmd/gottp/go.sum"
		grep -vE "^$mod $version(/go.mod)? " "$f" >"$f.new" || true
		mv "$f.new" "$f"
		(cd "$top/cmd/gottp" && go mod tidy)
		echo "Updated cmd/gottp/go.sum (git diff shows it): commit it, then run this script again on that commit."
		exit 1
	fi
	echo "cmd/gottp/go.sum at ${rev:0:12} doesn't match. It has:" >&2
	echo "${have:-  (no $mod $version lines)}" | sed 's/^/  /' >&2
	echo "Run again with --fix to write them." >&2
	exit 1
fi
echo "cmd/gottp/go.sum matches."

(cd "$tmp" && go install "$mod/cmd/gottp@$version")
out="$("$GOBIN/gottp" version)"
echo "go install $mod/cmd/gottp@$version: $out"
[[ "$out" == "gottp $version "* ]] || { echo "gottp version doesn't report $version" >&2; exit 1; }
echo "OK: tag $rev as $version and cmd/gottp/$version."
