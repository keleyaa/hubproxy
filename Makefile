.PHONY: web-build test vet

web-build:
	cd web && npm ci
	cd web && npm run build

test: web-build
	cd src && go test ./...

vet: web-build
	cd src && go vet ./...
