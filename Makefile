.PHONY: generate test vet

# Regenerate the sqlc Go package under storage/internal/queries from the .sql files.
generate:
	sqlc generate

test:
	go test ./...

vet:
	go vet ./...
