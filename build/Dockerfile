# syntax=docker/dockerfile:1

ARG GO_VERSION=1.27
ARG WASM_API_VER=v3
ARG APP_VERSION=1.0.0
ARG GITHUB_URL='https://github.com/x1unix/go-playground'
ARG PREV_GO_VERSION=1.26

FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS go-base

FROM go-base AS go-build
WORKDIR /tmp/playground
COPY go.mod go.sum ./
COPY cmd ./cmd
COPY pkg ./pkg
COPY internal ./internal
COPY tools ./tools

ARG WASM_API_VER
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    GOOS=js GOARCH=wasm go build \
        -buildvcs=false \
        -ldflags="-s -w" \
        -trimpath \
        -o ./wasm/analyzer@${WASM_API_VER}.wasm ./cmd/wasm/analyzer && \
    go run ./tools/pkgindexer imports -o ./data/imports.json && \
    go run ./tools/pkgindexer index -o ./data/go-index.json

ARG TARGETOS
ARG TARGETARCH
ARG APP_VERSION
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    echo "Building server for ${TARGETOS}/${TARGETARCH} with version ${APP_VERSION}" && \
    CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
        -o server \
        -ldflags="-X 'main.Version=${APP_VERSION}'" \
        ./cmd/playground

FROM --platform=$BUILDPLATFORM docker.io/library/node:22.22.0-alpine@sha256:e4bf2a82ad0a4037d28035ae71529873c069b13eb0455466ae0bc13363826e34 AS ui-build
WORKDIR /tmp/web
COPY web/package.json web/yarn.lock web/.yarnrc.yml ./
RUN --mount=type=cache,target=/root/.cache/yarn,sharing=locked \
    --mount=type=cache,target=/root/.cache/node/corepack,sharing=locked \
    corepack enable && \
    YARN_ENABLE_GLOBAL_CACHE=false \
    YARN_ENABLE_MIRROR=false \
    YARN_CACHE_FOLDER=/root/.cache/yarn \
    yarn install --immutable

ARG APP_VERSION
ARG GITHUB_URL
ARG GO_VERSION
ARG PREV_GO_VERSION
ARG WASM_API_VER
COPY web/ ./
COPY --from=go-base /usr/local/go/lib/wasm/wasm_exec.js ./src/lib/go/wasm_exec.js
RUN --mount=type=cache,target=/root/.cache/node/corepack,sharing=locked \
    VITE_VERSION=${APP_VERSION} \
    NODE_ENV=production \
    VITE_GITHUB_URL=${GITHUB_URL} \
    VITE_GO_VERSION=${GO_VERSION} \
    VITE_PREV_GO_VERSION=${PREV_GO_VERSION} \
    VITE_WASM_API_VER=${WASM_API_VER} \
    VITE_WASM_BASE_URL=/wasm \
    yarn build

FROM docker.io/library/golang:1.27-alpine@sha256:116c17d8c68fa18fe4d06e6701246279c4640780f2b45d91282fa33b3bc8e3b1 AS production
WORKDIR /opt/playground
ENV GOROOT=/usr/local/go
ENV APP_CLEAN_INTERVAL=10m
ENV APP_DEBUG=false
ENV APP_PLAYGROUND_URL='https://go.dev/_'
ENV APP_GTAG_ID=''
COPY --from=ui-build /tmp/web/build ./public
COPY --from=go-build /tmp/playground/wasm/ ./public/wasm/
COPY --from=go-build /tmp/playground/data/ ./public/data/
COPY --from=go-build /tmp/playground/server .
EXPOSE 8000
ENTRYPOINT ["/opt/playground/server", "-addr=:8000"]
