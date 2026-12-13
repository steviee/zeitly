# Version: from the git tag vMAJOR.MINOR.PATCH, without the "v" (see docs/releasing.md).
# Between tags: 0.1.0-3-gabc1234; without any tag: the short commit hash.
VERSION ?= $(patsubst v%,%,$(shell git describe --tags --always --dirty --match 'v[0-9]*' 2>/dev/null || echo dev))
GOFLAGS := CGO_ENABLED=0
LDFLAGS := -trimpath -ldflags "-s -w -X main.version=$(VERSION)"
DIST := dist

.PHONY: test agent server all clean vet image app dist version

all: agent server

version:
	@echo $(VERSION)

test:
	go vet ./...
	go test -race ./...

vet:
	go vet ./...

agent:
	$(GOFLAGS) go build $(LDFLAGS) -o bin/zeitly-agent ./cmd/zeitly-agent

server:
	$(GOFLAGS) go build $(LDFLAGS) -o bin/zeitly-server ./cmd/zeitly-server

clean:
	rm -rf bin $(DIST)

image:
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t zeitly:$(VERSION) .

# The parent app, built into internal/server/webapp/dist/app for the server to embed.
app:
	cd web && npm ci --no-audit --no-fund && npm run build

# Release tarballs plus sha256sums.txt in dist/: the agent for x86_64, the
# server for x86_64 and aarch64 (Raspberry Pi), each server with the x86_64
# agent it hands out and the files for a systemd service, plus the docs
# (docs/install-server.md). Build the app first (make app), or the server
# embeds an empty app.
PKG := packaging/aur/zeitly
# Docs that go into every tarball and package (docs/ in the tarball).
DOCS := docs/install-server.md docs/releasing.md docs/specs/2026-12-13-packages.md
STAGE := $(DIST)/stage
dist:
	rm -rf $(DIST)
	mkdir -p $(STAGE)
	GOARCH=amd64 $(GOFLAGS) go build $(LDFLAGS) -o $(STAGE)/zeitly-agent ./cmd/zeitly-agent
	d=zeitly-agent-$(VERSION)-linux-x86_64; mkdir -p $(STAGE)/$$d/docs && \
		cp $(STAGE)/zeitly-agent LICENSE README.md CHANGELOG.md $(STAGE)/$$d/ && \
		cp $(DOCS) $(STAGE)/$$d/docs/
	for a in x86_64:amd64 aarch64:arm64; do \
		d=zeitly-server-$(VERSION)-linux-$${a%%:*}; mkdir -p $(STAGE)/$$d/bin $(STAGE)/$$d/docs && \
		GOARCH=$${a##*:} $(GOFLAGS) go build $(LDFLAGS) -o $(STAGE)/$$d/zeitly-server ./cmd/zeitly-server && \
		cp $(STAGE)/zeitly-agent $(STAGE)/$$d/bin/zeitly-agent-$(VERSION) && \
		cp $(PKG)/zeitly-server.service $(PKG)/zeitly-server.env $(PKG)/zeitly-server.sysusers LICENSE README.md CHANGELOG.md $(STAGE)/$$d/ && \
		cp $(DOCS) $(STAGE)/$$d/docs/ || exit 1; \
	done
	cd $(STAGE) && for d in zeitly-*-linux-*; do \
		tar --owner=0 --group=0 --sort=name -czf ../$$d.tar.gz $$d || exit 1; done
	rm -rf $(STAGE)
	cd $(DIST) && sha256sum *.tar.gz > sha256sums.txt
