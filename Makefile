.PHONY: up down test verify kind-up kind-down verify-rollout

up:
	docker compose up --build --detach --wait --wait-timeout 40

down:
	docker compose down

test:
	go test -race ./...

verify:
	bash scripts/verify-compose.sh

kind-up:
	bash scripts/kind.sh up

kind-down:
	bash scripts/kind.sh down

verify-rollout:
	bash scripts/kind.sh verify
