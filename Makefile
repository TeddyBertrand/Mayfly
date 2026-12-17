# Shortcuts for building, testing, running Mayfly locally and benchmarking it.
.PHONY: build test vet-templates fmt-check lint dev compose-dev compose-down reaper smoke long workers runners check-clean crash classic-up classic-down codemap codemap-check hooks

# Same defaults as scripts/dev.sh; set the variables in the environment to override them.
MAYFLY_APP_ID ?= 5714458
MAYFLY_APP_KEY_FILE ?= $(HOME)/.config/mayfly/app.pem
DEMO_REPO ?= TeddyBertrand/mayfly-demo

build:
	go build ./...

test:
	go test ./...

# The copyable templates are left out of builds by their tags; this only checks they still compile.
vet-templates:
	go vet -tags "tooltemplate proxytemplate" ./...

fmt-check:
	@out="$$(gofmt -l .)"; \
	if [ -n "$$out" ]; then echo "unformatted files:"; echo "$$out"; exit 1; fi

lint: fmt-check
	golangci-lint run

dev:
	./scripts/dev.sh

# compose-dev runs mayfly and the reaper in Compose behind the tunnel; compose-down stops them.
compose-dev:
	./scripts/compose-dev.sh

compose-down:
	docker compose --profile tunnel down

reaper:
	MAYFLY_APP_ID=$(MAYFLY_APP_ID) MAYFLY_APP_KEY_FILE=$(MAYFLY_APP_KEY_FILE) go run ./cmd/reaper

# smoke runs the short demo job and follows it to the end.
smoke:
	gh workflow run mayfly-smoke -R $(DEMO_REPO)
	@sleep 3
	gh run watch -R $(DEMO_REPO) --exit-status $$(gh run list -R $(DEMO_REPO) --workflow mayfly-smoke --limit 1 --json databaseId --jq '.[0].databaseId')

# long starts the 10-minute demo job, used to crash mayfly mid-job.
long:
	gh workflow run mayfly-long -R $(DEMO_REPO)

# workers lists Mayfly containers with the labels the reaper reads.
workers:
	@docker ps -a --filter label=mayfly.job_id \
		--format 'table {{.ID}}\t{{.Status}}\t{{.Label "mayfly.runner_name"}}\t{{.Label "mayfly.owner"}}'

# runners lists the runner registrations GitHub holds for the demo repo.
runners:
	@gh api repos/$(DEMO_REPO)/actions/runners --jq '.runners[] | [.id, .name, .status, (.busy|tostring)] | @tsv'

# check-clean fails if any worker container or runner registration is left behind.
check-clean:
	@ids=$$(docker ps -aq --filter label=mayfly.job_id) || { echo "cannot reach Docker"; exit 1; }; \
	n=$$(printf '%s' "$$ids" | grep -c . || true); \
	r=$$(gh api repos/$(DEMO_REPO)/actions/runners --jq '[.runners[] | select(.name | startswith("mayfly-"))] | length') || { echo "cannot reach GitHub"; exit 1; }; \
	echo "worker containers: $$n, runner registrations: $$r"; \
	[ "$$n" -eq 0 ] && [ "$$r" -eq 0 ]

# classic-up registers and starts the stock self-hosted runner for benchmarks; classic-down removes it.
classic-up:
	DEMO_REPO=$(DEMO_REPO) ./scripts/classic-runner.sh up

classic-down:
	DEMO_REPO=$(DEMO_REPO) ./scripts/classic-runner.sh down

# crash kills the mayfly started by make dev with SIGKILL, so it cannot clean up: its workers become orphans.
crash:
	pkill -9 -f 'mayfly-dev\.[A-Za-z0-9]+/mayfly$$'

# codemap is a separate tool (github.com/TeddyBertrand/codemap), pinned here; bump the version to upgrade it.
CODEMAP_VERSION ?= v0.2.0
CODEMAP ?= go run github.com/TeddyBertrand/codemap/cmd/codemap@$(CODEMAP_VERSION)
# The pre-commit hook passes -require, which refuses staged files that lack a short description.
CODEMAP_FLAGS ?=

# codemap writes CODEMAP.md from the staged files, so git add first; the pre-commit hook does both.
codemap:
	$(CODEMAP) $(CODEMAP_FLAGS) -cmd "make codemap"

# codemap-check fails, and changes nothing, when the committed CODEMAP.md is stale. CI runs it.
codemap-check:
	$(CODEMAP) -check -cmd "make codemap"

# hooks makes git run the scripts in .githooks, once per clone.
hooks:
	git config core.hooksPath .githooks
