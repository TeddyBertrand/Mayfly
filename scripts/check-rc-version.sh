#!/usr/bin/env bash
# Refuse a release candidate that is misnamed, not from dev, already released or already published.
set -euo pipefail

rc="${1:?usage: check-rc-version.sh VERSION GIT_REF IMAGE...}"
ref="${2:?usage: check-rc-version.sh VERSION GIT_REF IMAGE...}"
shift 2

candidate_branch="refs/heads/dev"
candidate_pattern='^[0-9]+\.[0-9]+\.[0-9]+-rc\.[1-9][0-9]*$'

fail() {
	echo "check-rc-version.sh: $*" >&2
	exit 1
}

[[ "$rc" =~ $candidate_pattern ]] || fail "'$rc' is not X.Y.Z-rc.N"
[[ "$ref" == "$candidate_branch" ]] || fail "candidates are published from dev only, not $ref"

tag="v${rc%-rc.*}"
status=0
git ls-remote --exit-code --tags origin "refs/tags/$tag" >/dev/null || status=$?
# git ls-remote --exit-code returns 2 only when the remote has no such ref.
[[ "$status" != 0 ]] || fail "$tag is already released"
[[ "$status" == 2 ]] || fail "could not look up $tag on origin"

for image in "$@"; do
	if out="$(docker buildx imagetools inspect "$image:$rc" 2>&1)"; then
		fail "$image:$rc already exists, use the next rc number"
	fi
	# Only "not found" means the name is free; a registry or login error must not allow an overwrite.
	[[ "$out" == *"not found"* ]] || fail "could not check $image:$rc: $out"
done
