OFFLINE := test-contracts test-e2e demo examples test-routing test-plugins test-discovery test-host-contracts test-eval
TAGGED := test-backend test-web test-fullstack test-oci-live test-browser-live test-live-review
VERSION := 0.1.0
BUILD_FLAGS := -trimpath -buildvcs=false -ldflags '-s -w -buildid= -X main.version=$(VERSION)'
PLATFORMS := darwin-arm64 linux-amd64 linux-arm64

.PHONY: install test-live build test race vet fmt-check check $(OFFLINE) $(TAGGED) test-sandbox dist

build:
	CGO_ENABLED=0 go build $(BUILD_FLAGS) -o tmp/taskcheck ./cmd/taskcheck

install:
	./scripts/install.sh

dist:
	@mkdir -p dist
	@set -eu; for target in $(PLATFORMS); do \
		echo "Building $$target"; \
		CGO_ENABLED=0 GOOS=$${target%-*} GOARCH=$${target#*-} \
			go build $(BUILD_FLAGS) -o "dist/taskcheck-$$target" ./cmd/taskcheck; \
	done
	cd dist && shasum -a 256 $(addprefix taskcheck-,$(PLATFORMS)) > SHA256SUMS

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@files=$$(gofmt -l cmd internal schemas roles prompts runners testdata) || exit 1; \
	if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

check: fmt-check vet test

test-contracts:
	go test ./... -run 'Test(Contract|T(01|04|07|08|09|10|11|33|35|39|48|68)|ServiceCodes|CLIConflicts)'

test-e2e:
	go test -count=1 ./cmd/taskcheck -run 'TestE2E|^TestT.*_Replay(Contacts|Members|Orders|Web|Learning|FullRecheck|BlockerOrder|RepeatedRead|RegistryDrift)$$'

demo: examples
	@echo "simulation=true · evaluation=false · execution=replay"
	@echo "Отчёты — $(CURDIR)/examples/reports"

examples:
	TASKCHECK_REPORT_EXAMPLES="$(CURDIR)/examples/reports" go test -count=1 -v ./cmd/taskcheck -run '^TestT21_ReplayExamples$$'

# Run each suite even if one lacks prerequisites. Preserve real test failures.
test-sandbox:
	@status=0; for suite in test-backend test-web test-fullstack; do \
		$(MAKE) $$suite || status=1; \
	done; exit $$status

$(TAGGED): tags = sandbox browser
$(TAGGED): timeout = 60m
test-backend: suite=Backend
test-web: suite=Web
test-fullstack: suite=Fullstack
test-backend test-web test-fullstack: args = ./cmd/taskcheck -run '^TestT.*_Sandbox$(suite)'
test-oci-live: args = ./internal/sandbox/... -run Live
test-browser-live: export TASKCHECK_ALLOW_HOST_BROWSER = 1
test-browser-live: args = ./internal/browser -run '^TestT70_HostChrome$$'
test-live-review: tags = live
test-live-review: timeout = 30m
test-live-review: args = ./cmd/taskcheck -run '^TestT15_T43_LiveReview$$'

$(TAGGED):
	@mkdir -p tmp; log=$$(mktemp tmp/test-log.XXXXXX) || exit 1; trap 'rm -f "$$log"' EXIT; \
	go test -tags '$(tags)' -count=1 -timeout $(timeout) -v $(args) >"$$log" 2>&1 || { cat "$$log"; exit 1; }; \
	cat "$$log"; \
	grep -q '^=== RUN' "$$log" || exit 1; \
	if grep -q '^[[:space:]]*--- SKIP:' "$$log" && test "$(ALLOW_SKIP)" != 1; then exit 1; fi

test-plugins:
	go test -count=1 ./internal/hostplugin -run '^TestT15_Plugin'

test-host-contracts:
	go test -count=1 ./internal/hostplugin -run '^TestT(15_Host|44_|63_|64_)'

test-routing:
	go test -count=1 ./internal/routing ./internal/planner ./internal/app ./cmd/taskcheck -run '^Test(T(07|76|77|84)_|ContractPlanEdits)'

test-discovery:
	go test -count=1 ./internal/discovery ./internal/registry ./internal/scenario ./internal/openapi
	go test -count=1 ./cmd/taskcheck -run '^TestE2E_T80_'

test-eval:
	go test -count=1 ./internal/eval
	go run ./cmd/taskcheck eval --suite testdata/eval/suite.yaml > /dev/null

test-live: build
	@case "$$XDG_CONFIG_HOME" in /*) cfg=$$XDG_CONFIG_HOME ;; *) cfg=$$HOME/.config ;; esac; \
	if [ "$$TASKCHECK_LIVE" != 1 ]; then \
		echo "SKIP: set TASKCHECK_LIVE=1 to authorize a provider call" >&2; \
		test "$(ALLOW_SKIP)" = 1; \
	elif [ ! -f "$$cfg/taskcheck/config.yaml" ]; then \
		echo "SKIP: missing user configuration for live profile" >&2; \
		test "$(ALLOW_SKIP)" = 1; \
	else \
		profile=$${TASKCHECK_PROFILE:-solo}; \
		result=$$(tmp/taskcheck doctor --live "$$profile" 2>&1); code=$$?; \
		printf '%s\n' "$$result"; \
		if test "$$code" != 0; then \
			case "$$result" in "live: auth"|*"executable file not found"*) ;; *) exit "$$code" ;; esac; \
			echo "SKIP: profile $$profile unavailable" >&2; test "$(ALLOW_SKIP)" = 1; \
		fi; \
	fi
