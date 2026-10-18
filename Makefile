.PHONY: backend frontend check

backend:
	cd backend && go run ./cmd/server

frontend:
	cd frontend && npm run dev

check:
	sh scripts/check.sh
