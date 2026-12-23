M1_TARGETS := test-contracts test-e2e demo
M2_TARGETS := test-plugins test-discovery test-routing test-host-contracts test-eval \
              test-backend test-web test-fullstack test-sandbox test-live

.PHONY: build test race vet fmt-check check $(M1_TARGETS) $(M2_TARGETS)

build:
	go build -o tmp/taskcheck ./cmd/taskcheck

test:
	go test ./...

race:
	go test -race ./...

vet:
	go vet ./...

fmt-check:
	@files=$$(gofmt -l cmd internal schemas) || exit 1; \
	if [ -n "$$files" ]; then echo "$$files"; exit 1; fi

check: fmt-check vet test

$(M1_TARGETS) $(M2_TARGETS):
	@echo "unsupported: появится в $(if $(filter $@,$(M1_TARGETS)),M1,M2)" >&2
	@exit 2
