.PHONY: generate test vet

# Regenerate the internal/db/queries Go package from the .sql query files.
generate:
	sqlc generate

test:
	go test ./...

vet:
	go vet ./...
