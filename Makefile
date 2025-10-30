.PHONY: help build run test clean docker-build docker-run fmt lint deps

# Variables
BINARY_NAME=patreon-proxy
DOCKER_IMAGE=patreon-proxy
DOCKER_TAG=latest
MAIN_PATH=./cmd/patreon-proxy

# Default target
help: ## Show this help message
	@echo 'Usage: make [target]'
	@echo ''
	@echo 'Available targets:'
	@awk 'BEGIN {FS = ":.*?## "} /^[a-zA-Z_-]+:.*?## / {printf "  %-15s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build the application
	go build -o bin/$(BINARY_NAME) $(MAIN_PATH)

run: ## Run the application
	go run $(MAIN_PATH)

test: ## Run tests
	go test -v ./...

test-race: ## Run tests with race detector
	go test -race -v ./...

test-coverage: ## Run tests with coverage
	go test -v -coverprofile=coverage.out ./...
	go tool cover -html=coverage.out -o coverage.html

clean: ## Clean build artifacts
	rm -rf bin/
	rm -f coverage.out coverage.html

docker-build: ## Build Docker image
	docker build -t $(DOCKER_IMAGE):$(DOCKER_TAG) .

docker-run: ## Run Docker container
	docker run --rm \
		--env-file .env \
		-p 8080:8080 \
		$(DOCKER_IMAGE):$(DOCKER_TAG)

fmt: ## Format code
	go fmt ./...
	gofmt -s -w .

lint: ## Run linters
	@if ! which golangci-lint > /dev/null; then \
		echo "golangci-lint not installed. Install it from https://golangci-lint.run/usage/install/"; \
		exit 1; \
	fi
	golangci-lint run

deps: ## Download dependencies
	go mod download
	go mod tidy

deps-update: ## Update dependencies
	go get -u ./...
	go mod tidy

dev: ## Run with hot reload (requires air)
	@if ! which air > /dev/null; then \
		echo "air not installed. Install it with: go install github.com/cosmtrek/air@latest"; \
		exit 1; \
	fi
	air

migrate: ## Run database migrations
	@echo "Running database schema creation..."
	@go run $(MAIN_PATH) --migrate-only