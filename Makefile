.PHONY: verify vet test race test-react test-registry check-all

verify:
	go mod verify

vet:
	go vet ./...

test:
	go test -count=1 ./...

race:
	go test -race -count=1 ./...

test-react:
	cd ui/react && npm ci --ignore-scripts && npm test && npm run typecheck && npm run build:launcher

test-registry:
	node --test services/remote-registry/test/*.test.mjs

check-all: verify vet race test-react test-registry
