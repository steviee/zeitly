# zeitly-server mit eingebetteter Agent-Binary.
# Bauen aus dem Repo-Wurzelverzeichnis:
#   docker build -f deploy/Dockerfile -t zeitly:dev .
ARG GO_VERSION=1.26

FROM golang:${GO_VERSION} AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ENV CGO_ENABLED=0
RUN go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/zeitly-server ./cmd/zeitly-server \
 && go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/bin/zeitly-agent-${VERSION} ./cmd/zeitly-agent \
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
