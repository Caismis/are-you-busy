# syntax=docker/dockerfile:1

ARG GO_IMAGE=golang:1.27.5-bookworm
ARG RUNTIME_IMAGE=alpine:3.21
FROM ${GO_IMAGE} AS build

WORKDIR /src
COPY server/go.mod server/go.sum ./
RUN go mod download
COPY server/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/agw ./cmd/agw \
    && CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/agw-agent ./cmd/agw-agent

ARG RUNTIME_IMAGE
FROM ${RUNTIME_IMAGE}

RUN apk add --no-cache wget \
    && addgroup -S agw \
    && adduser -S -G agw -h /data agw \
    && mkdir -p /data \
    && chown agw:agw /data

COPY --from=build /out/agw /usr/local/bin/agw
COPY --from=build /out/agw-agent /usr/local/bin/agw-agent

USER agw
ENV AGW_ADDR=:8787 \
    AGW_DB=/data/agw.db
VOLUME ["/data"]
EXPOSE 8787

HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
    CMD wget -q -O /dev/null http://127.0.0.1:8787/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/agw"]
