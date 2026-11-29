.PHONY: default ui check test build image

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
