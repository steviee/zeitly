# zeitly-server with the agent binary embedded.
# Build from the repository root:
#   docker build -f deploy/Dockerfile -t zeitly:dev .
# Multi-arch (the release builds linux/amd64 and linux/arm64): the build
# stages run on the build machine and cross-compile; the agent is always
# x86_64, because the PCs are.
ARG GO_VERSION=1.26
ARG NODE_VERSION=22

# The parent app (web/), built into the Go server's embed directory.
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-bookworm-slim AS app
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:${GO_VERSION} AS build
ARG TARGETARCH
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=app /src/internal/server/webapp/dist/app ./internal/server/webapp/dist/app
ARG VERSION=dev
ENV CGO_ENABLED=0
RUN GOARCH=${TARGETARCH:-amd64} go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/zeitly-server ./cmd/zeitly-server \
 && GOARCH=amd64 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/bin/zeitly-agent-${VERSION} ./cmd/zeitly-agent \
 && mkdir -p /out/data

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/zeitly-server /usr/local/bin/zeitly-server
COPY --from=build /out/bin/ /opt/zeitly/bin/
COPY --from=build --chown=65532:65532 /out/data /data
ENV ZEITLY_DATA=/data \
    ZEITLY_HTTP=:8080 \
    ZEITLY_AGENT_HTTPS=:8443 \
    ZEITLY_BIN=/opt/zeitly/bin \
    TZ=Europe/Berlin
VOLUME /data
EXPOSE 8080 8443
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/zeitly-server"]
