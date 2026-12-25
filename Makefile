.PHONY: up down logs cli proto test server

# protoc plugins installed with `go install` live here
export PATH := $(PATH):$(shell go env GOPATH)/bin

up: ## build and start everything
	docker compose up -d --build

down:
	docker compose down

logs:
	docker compose logs -f server

# make cli ARGS="insights"
cli:
	docker compose run --rm cli $(ARGS)

# Regenerate Go code from proto/ (needs protoc, protoc-gen-go, protoc-gen-go-grpc)
proto:
	protoc -I proto \
		--go_out=server/gen --go_opt=paths=source_relative \
		--go-grpc_out=server/gen --go-grpc_opt=paths=source_relative \
		proto/wisexpense/v1/wisexpense.proto

test:
	cd server && go test ./...

# Run the server without Docker (reads .env if present)
server:
	cd server && set -a && [ -f ../.env ] && . ../.env; set +a; go run ./cmd/wisexpense-server
