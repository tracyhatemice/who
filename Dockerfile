FROM --platform=$BUILDPLATFORM node:25-alpine AS ui

ENV COREPACK_ENABLE_DOWNLOAD_PROMPT=0
RUN corepack enable && corepack prepare pnpm@10.33.0 --activate

WORKDIR /ui

COPY ui/package.json ui/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile

COPY ui/ ./
RUN pnpm run build

FROM golang:1-alpine AS builder

ENV GOTOOLCHAIN=auto

RUN apk --no-cache --no-progress add ca-certificates tzdata upx \
    && update-ca-certificates \
    && mkdir -p /data

WORKDIR /go/who

COPY go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=ui /ui/dist ./ui/dist

RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o who . \
    && (upx --best --lzma who || true)

# Create a minimal container to run a Golang static binary
FROM scratch

ENV WHO_DATA_DIR=/data

COPY --from=builder /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=builder /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/
COPY --from=builder /go/who/who /who
COPY --from=builder /data /data

VOLUME ["/data"]
EXPOSE 80
ENTRYPOINT ["/who"]
