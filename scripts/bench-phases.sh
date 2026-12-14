#!/usr/bin/env bash
# Start Mayfly with the cache and large workers, then run the step breakdown from the bench page.
set -euo pipefail

cd "$(dirname "$0")/.."

# The jobs, one per language, with one warm-up to fill the caches and one measured try.
jobs=${JOBS:-cibench-cli cibench-fd cibench-vue cibench-pydantic}
warmup=1
runs=1
# START=0 sets everything up and leaves starting the run to the page.
start=${START:-1}
page=${BENCH_PUBLISH:-127.0.0.1:3004}

# The real-project jobs need a C compiler, more memory than the default and 2 CPUs, as hosted runners have.
export MAYFLY_WORKER_IMAGE=${WORKER_IMAGE:-mayfly-worker:gcc}
export MAYFLY_WORKER_MEMORY=14g
export MAYFLY_WORKER_TMPFS_SIZE=13g
export MAYFLY_WORKER_CPUS=2
export MAYFLY_CACHE_URL=http://cache:3000/

# fail prints a message to stderr and exits.
fail() {
	echo "bench-phases.sh: $*" >&2
	exit 1
}

docker info >/dev/null 2>&1 || fail "Docker is not running"
docker image inspect "$MAYFLY_WORKER_IMAGE" >/dev/null 2>&1 || docker build -t "$MAYFLY_WORKER_IMAGE" images/worker
docker run --rm --entrypoint sh "$MAYFLY_WORKER_IMAGE" -c 'command -v gcc' >/dev/null ||
	fail "$MAYFLY_WORKER_IMAGE has no C compiler; remove it and rebuild from a branch that has #244"

docker compose --profile cache up -d --wait cache
./scripts/compose-dev.sh
docker compose --profile bench up -d --build --no-deps bench
curl -fsS --retry 15 --retry-connrefused --retry-delay 2 -o /dev/null "http://$page/" ||
	fail "the bench page does not answer, see: docker compose logs bench"

if [[ $start == 1 ]]; then
	form=(-d runner=hosted -d runner=mayfly -d preset=custom -d "warmup=$warmup" -d "runs=$runs" -d "name=step-breakdown-$(date -u +%H%M)")
	for job in $jobs; do
		form+=(-d "job=$job")
	done
	code=$(curl -sS -o /dev/null -w '%{http_code}' "http://$page/runs" "${form[@]}")
	[[ $code == 303 ]] || fail "the run did not start (HTTP $code); is one already running? See http://$page/"
fi

printf '\n  Bench page: http://%s/\n  Stop a run with its Stop button. Results land in bench/results.\n\n' "$page"
