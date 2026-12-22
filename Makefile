# @INFO: Builds and tests ontology-to-schema-gen. Run `make help` for the list of targets.
#
# @NOTE: Expects the changes from `ontology-to-schema-gen.patch` to be applied.

BINARY  ?= dist/ontology-to-schema-gen
INPUT   ?= examples/fleet-management-ontology
OUTPUT  ?= generated
GO      ?= go
NPM     ?= npm
LEAN    ?= lean

# @HINT: Passed to the generated property tests, e.g. `make test-spec SPEC_RUNS=1000`.
SPEC_RUNS ?= 100
# @HINT: Module that connects the generated tests to the real system, e.g. `SPEC_DRIVER=./http-driver.ts`.
SPEC_DRIVER ?=

VERIFICATION := $(OUTPUT)/verification
GO_SOURCES   := $(shell find . -name '*.go' -not -path './$(OUTPUT)/*') \
                $(wildcard generator/templates/*) go.mod go.sum

.DEFAULT_GOAL := help

.PHONY: help build install fmt fmt-check vet test test-race cover \
        generate generate-strict test-spec typecheck-spec prove verify ci clean

help: ## Show this list
	@grep -hE '^[a-zA-Z_-]+:.*## ' $(MAKEFILE_LIST) | \
		awk 'BEGIN { FS = ":.*## " } { printf "  \033[36m%-16s\033[0m %s\n", $$1, $$2 }'


build: $(BINARY) ## Build the command-line program

# @HINT: Rebuilds only when a Go file, a template or the module files change.
$(BINARY): $(GO_SOURCES)
	$(GO) build -trimpath -o $@ .

install: ## Install the program into $GOPATH/bin
	$(GO) install -trimpath .

fmt: ## Format the Go code
	gofmt -w .

fmt-check: ## Fail when Go code is not formatted
	@unformatted="$$(gofmt -l .)"; \
	if [ -n "$$unformatted" ]; then echo "Not formatted:"; echo "$$unformatted"; exit 1; fi

vet: ## Run go vet
	$(GO) vet ./...

test: ## Run the Go tests
	$(GO) test ./...

test-race: ## Run the Go tests with the race detector
	$(GO) test -race ./...

cover: ## Run the Go tests and open a coverage report
	$(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out | tail -1
	$(GO) tool cover -html=coverage.out -o coverage.html
	@echo "Report: coverage.html"

generate: $(BINARY) ## Generate SQL, OpenAPI, tests and Lean proofs from INPUT
	./$(BINARY) -input $(INPUT) -output $(OUTPUT) -sql -tests -lean

generate-strict: $(BINARY) ## Same as generate, but warnings are errors
	./$(BINARY) -input $(INPUT) -output $(OUTPUT) -sql -tests -lean -strict

# @NOTE: `npm install` runs once; delete $(VERIFICATION)/node_modules to force it again.
$(VERIFICATION)/node_modules: $(VERIFICATION)/package.json
	cd $(VERIFICATION) && $(NPM) install --no-audit --no-fund
	@touch $@

$(VERIFICATION)/package.json:
	@echo "Run 'make generate' first." && exit 1

typecheck-spec: $(VERIFICATION)/node_modules ## Type-check the generated tests
	cd $(VERIFICATION) && npx tsc --noEmit

test-spec: $(VERIFICATION)/node_modules ## Run the generated unit and property tests
	cd $(VERIFICATION) && SPEC_RUNS=$(SPEC_RUNS) SPEC_DRIVER=$(SPEC_DRIVER) $(NPM) test

prove: ## Check the generated Lean proofs (needs Lean 4)
	@command -v $(LEAN) >/dev/null || { echo "Lean 4 not found; see https://lean-lang.org or set LEAN=/path/to/lean"; exit 1; }
	$(LEAN) $(OUTPUT)/lean/Ontology.lean
	@echo "All theorems proven."

verify: generate-strict typecheck-spec test-spec prove ## Generate, then run every verification step

## ---- All together -------------------------------------------------------

ci: fmt-check vet test verify ## Everything a CI pipeline should run

clean: ## Remove the program and every generated file
	rm -rf $(BINARY) $(OUTPUT) coverage.out coverage.html