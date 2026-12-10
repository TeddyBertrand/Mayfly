#!/bin/sh
# Job-completed hook: lists the actions the job downloaded for Mayfly to learn (decision 039).
actions_dir=${MAYFLY_ACTIONS_DIR:-/home/runner/_work/_actions}
out=${MAYFLY_ACTIONS_OUT:-/var/lib/mayfly/actions}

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
exit 0
