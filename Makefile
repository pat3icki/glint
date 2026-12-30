.PHONY: generate test vet live-image live-up live-down live-test

# Regenerate the sqlc Go package under storage/internal/queries from the .sql files.
generate:
	sqlc generate

test:
	go test ./...

vet:
	go vet ./...

# Build and run the local live-testing stack (PostgreSQL + Anvil).
live-image:
	docker build -t glint-live-tests -f tests/Dockerfile tests/

live-up: live-image
	docker run -d --name glint-live -p 5432:5432 -p 8545:8545 glint-live-tests
	@until docker exec glint-live pg_isready -q; do sleep 1; done

live-down:
	-docker rm -f glint-live

# Run live integration tests on the host against the container from live-up.
live-test:
	GLINT_LIVE=1 go test -count=1 -v ./tests/...
