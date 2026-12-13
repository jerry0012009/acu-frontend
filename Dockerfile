FROM oven/bun:1@sha256:0733e50325078969732ebe3b15ce4c4be5082f18c4ac1a0f0ca4839c2e4e42a7 AS builder

WORKDIR /build/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY ./web ./
COPY ./VERSION /build/VERSION
RUN DISABLE_ESLINT_PLUGIN='true' VITE_REACT_APP_VERSION=$(cat /build/VERSION) bun run build

FROM golang:1.26.1-alpine@sha256:2389ebfa5b7f43eeafbd6be0c3700cc46690ef842ad962f6c5bd6be49ed82039 AS builder2
ENV GO111MODULE=on CGO_ENABLED=0

ARG TARGETOS
ARG TARGETARCH
ENV GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH:-amd64}
ENV GOEXPERIMENT=greenteagc

WORKDIR /build

ADD go.mod go.sum ./
RUN go mod download

COPY . .
COPY --from=builder /build/web/dist ./web/dist
ARG BUILD_COMMIT_SHA=unknown
ARG BUILD_TIME=unknown
ARG BUILD_BRANCH=unknown
ARG SCHEMA_VERSION=acu_usage_finalize_rc22
RUN --mount=type=cache,id=acu-console-go-build,target=/root/.cache/go-build \
    go build -ldflags "-s -w -X 'github.com/QuantumNous/new-api/common.Version=$(cat VERSION)' -X 'github.com/QuantumNous/new-api/common.BuildCommit=${BUILD_COMMIT_SHA}' -X 'github.com/QuantumNous/new-api/common.BuildTime=${BUILD_TIME}' -X 'github.com/QuantumNous/new-api/common.BuildBranch=${BUILD_BRANCH}' -X 'github.com/QuantumNous/new-api/common.SchemaVersion=${SCHEMA_VERSION}'" -o new-api

FROM debian:bookworm-slim@sha256:f06537653ac770703bc45b4b113475bd402f451e85223f0f2837acbf89ab020a

RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates tzdata libasan8 wget python3-reportlab fonts-wqy-zenhei \
    && rm -rf /var/lib/apt/lists/* \
    && update-ca-certificates

ARG BUILD_COMMIT_SHA=unknown
ARG BUILD_TIME=unknown
ARG SCHEMA_VERSION=acu_usage_finalize_rc22
LABEL org.opencontainers.image.revision=$BUILD_COMMIT_SHA \
      org.opencontainers.image.created=$BUILD_TIME \
      io.acu.schema.version=$SCHEMA_VERSION \
      io.acu.user-id-writer=v1 \
      io.acu.release.features="skip-auto-migrate,static-export,acu-mem-ingress-v1"

COPY --from=builder2 /build/new-api /
# Retained by the blue/green publisher for already-open browser sessions.
COPY --from=builder /build/web/dist/static /opt/acu-web/static
COPY NOTICE THIRD-PARTY-LICENSES.md /licenses/
EXPOSE 3000
WORKDIR /data
ENTRYPOINT ["/new-api"]
