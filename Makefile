.PHONY: backend frontend build test check docker

backend:
	cd backend && go run ./cmd/server

frontend:
	cd frontend && npm run dev

build:
	cd frontend && npm run build
	cd backend && mkdir -p bin && go build -trimpath -o bin/readio ./cmd/server

test:
	cd backend && test -z "$$(gofmt -l .)" && go vet ./... && go test ./... -count=1

check:
	sh scripts/check.sh

docker:
	docker build -t readio:local .
