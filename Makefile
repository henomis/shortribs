# shortribs — common tasks. Run "make help" for the list.

BIN := shortribs
PKG := ./cmd/shortribs

.DEFAULT_GOAL := build
.PHONY: help build install test race fmt vet lint check license site clean

help: ## List the targets
	@awk -F ':.*## ' '/^[a-z-]+:.*## /{printf "  %-10s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build ./shortribs
	go build -o $(BIN) $(PKG)

install: ## Install shortribs into GOBIN
	go install $(PKG)

test: ## Run the tests
	go test ./...

race: ## Run the tests with the race detector
	go test -race ./...

fmt: ## Format the code
	gofmt -w .

vet: ## Run go vet
	go vet ./...

# The version is the one in .github/workflows/checks.yml: change them together.
# It cannot lint with a Go newer than its own, so it runs with the one of go.mod.
lint: ## Run golangci-lint, as the CI does
	GOTOOLCHAIN=go$$(go list -m -f '{{.GoVersion}}') go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.12.2 run ./...

check: vet test ## Check formatting, vet and test: what to run before a commit
	@test -z "$$(gofmt -l .)" || { echo "not formatted:"; gofmt -l .; exit 1; }

license: ## Add the missing license headers, needs github.com/google/addlicense
	find . -type f -name '*.go' -exec addlicense -c "Simone Vellei" -l apache {} +

site: ## Serve the website in web/ on http://localhost:8000
	python3 -m http.server 8000 --directory web

clean: ## Remove the built binary
	rm -f $(BIN)
