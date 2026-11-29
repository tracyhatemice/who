.PHONY: default ui check test build image e2e e2e-up e2e-down

IMAGE_NAME := ghcr.io/tracyhatemice/who

default: check test build

ui:
	pnpm --dir ui install --frozen-lockfile && pnpm --dir ui run build

build: ui
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o who .

test:
	go test -v -cover ./...

check:
	golangci-lint run

image:
	docker build -t $(IMAGE_NAME) .

e2e:
	bash e2e/scripts/run.sh

e2e-up:
	bash e2e/scripts/run.sh --up-only

e2e-down:
	bash e2e/scripts/run.sh --down-only
