M1_TARGETS := test-contracts test-e2e demo
M2_READY   := test-routing test-plugins test-discovery test-host-contracts test-oci-live test-browser-live
M2_TARGETS := test-eval test-backend test-web test-fullstack test-sandbox

.PHONY: test-live build test race vet fmt-check check $(M1_TARGETS) $(M2_READY) $(M2_TARGETS)

build:
	go build -o tmp/taskcheck ./cmd/taskcheck

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@files=$$(gofmt -l cmd internal schemas roles prompts testdata) || exit 1; \
	if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

check: fmt-check vet test

test-contracts:
	go test ./... -run 'Test(Contract|T(01|04|07|08|09|10|11|33|35|39|48|68)|ServiceCodes|CLIConflicts)'

test-e2e:
	go test ./cmd/taskcheck -run 'TestE2E'

demo:
	TASKCHECK_DEMO=1 go test -v -count=1 ./cmd/taskcheck -run '^TestE2E_T05_OutsideDiff$$'

test-plugins:
	go test -count=1 ./internal/hostplugin -run '^TestT15_Plugin'

test-host-contracts:
	go test -count=1 ./internal/hostplugin -run '^TestT(15_HostLaunch|44_|63_|64_)'

test-routing:
	go test -count=1 ./internal/routing ./internal/planner ./internal/app ./cmd/taskcheck -run '^Test(T(07|76|77|84)_|ContractPlanEdits)'

test-discovery:
	go test -count=1 ./internal/discovery ./internal/registry ./internal/scenario ./internal/openapi
	go test -count=1 ./cmd/taskcheck -run '^TestE2E_T80_'

# Живые проверки исполнителей: Docker Engine API и Chrome хоста. Пропуск = SKIP с причиной.
test-oci-live:
	go test -tags sandbox -count=1 -v ./internal/sandbox/...

test-browser-live:
	TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags browser -count=1 -v ./internal/browser -run TestT70_HostChrome

$(M2_TARGETS):
	@echo "unsupported: появится в M2" >&2
	@exit 2

test-live:
	@if [ "$$TASKCHECK_LIVE" != 1 ]; then echo "skipped: set TASKCHECK_LIVE=1" >&2; exit 2; fi
	go run ./cmd/taskcheck doctor --live "$${TASKCHECK_PROFILE:-solo}"
