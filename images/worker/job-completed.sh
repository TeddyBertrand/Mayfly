#!/bin/sh
# Job-completed hook: lists the actions and toolchains a job used, for Mayfly to learn (decision 039).
actions_dir=${MAYFLY_ACTIONS_DIR:-/home/runner/_work/_actions}
out=${MAYFLY_ACTIONS_OUT:-/var/lib/mayfly/actions}
tool_cache=${RUNNER_TOOL_CACHE:-/opt/hostedtoolcache}
tools_out=${MAYFLY_TOOLCHAINS_OUT:-/var/lib/mayfly/toolchains}

# Runs while _work still exists, even on tmpfs. Whatever happens here, the job's result must not change.
{
	for marker in "$actions_dir"/*/*/*.completed "$actions_dir"/*/*/*/*.completed; do
		[ -e "$marker" ] || continue
		rel=${marker#"$actions_dir"/}
		rel=${rel%.completed}
		owner=${rel%%/*}
		rest=${rel#*/}
		printf '%s/%s@%s\n' "$owner" "${rest%%/*}" "${rest#*/}"
	done
} >"$out" 2>/dev/null || true

# The runner puts every directory a step added with core.addPath on this script's PATH, so a tool cache
# entry in it was used by the job, baked or not. The file is written even when empty: its presence tells
# Mayfly the report works.
{
	set -f
	old_ifs=$IFS
	IFS=:
	for dir in $PATH; do
		case "$dir" in
		"$tool_cache"/*/*/*)
			rel=${dir#"$tool_cache"/}
			tool=${rel%%/*}
			rest=${rel#*/}
			version=${rest%%/*}
			rest=${rest#*/}
			printf '%s/%s/%s\n' "$tool" "$version" "${rest%%/*}"
			;;
		esac
	done
	IFS=$old_ifs
	set +f
	# Rust lives outside the tool cache. The learned image already has a default, so report it only if the
	# job changed it or cargo did real work, which leaves .package-cache behind.
	rustup_home=${RUSTUP_HOME:-/home/runner/.rustup}
	settings=$rustup_home/settings.toml
	if [ -r "$settings" ]; then
		found=$(sed -n \
			-e 's/^default_toolchain = "\([0-9a-z.]*\)-x86_64-unknown-linux-gnu"$/rust\/\1\/x64/p' \
			-e 's/^default_toolchain = "\([0-9a-z.]*\)-aarch64-unknown-linux-gnu"$/rust\/\1\/arm64/p' \
			"$settings")
		baked=$(cat "$rustup_home/mayfly-default")
		name=${found#rust/}
		name=${name%/*}
		if [ -n "$found" ] && { [ "$name" != "$baked" ] || [ -e "${CARGO_HOME:-/home/runner/.cargo}/.package-cache" ]; }; then
			printf '%s\n' "$found"
		fi
	fi
} >"$tools_out" 2>/dev/null || true
exit 0
