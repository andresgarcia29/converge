# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
ARG VERSION=dev
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/converge-worker ./cmd/converge-worker
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w -X main.version=${VERSION}" -o /out/converge-cli ./cmd/converge-cli

FROM alpine:3.21
RUN apk add --no-cache git ca-certificates && \
    addgroup -g 65532 -S nonroot && \
    adduser -u 65532 -S -G nonroot -h /tmp nonroot
COPY --from=builder /out/converge-worker /usr/local/bin/converge-worker
COPY --from=builder /out/converge-cli /usr/local/bin/converge-cli

USER 65532:65532
ENV HOME=/tmp TMPDIR=/tmp
EXPOSE 8080 8090 8091 9090

ENTRYPOINT ["/usr/local/bin/converge-worker"]
