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

# Release tarballs for linux/x86_64 plus sha256sums.txt in dist/.
# Build the app first (make app), or the server embeds an empty app.
dist: all
	rm -rf $(DIST) && mkdir -p $(DIST)
	for b in agent server; do \
		d=zeitly-$$b-$(VERSION)-linux-x86_64; \
		mkdir -p $(DIST)/$$d && cp bin/zeitly-$$b LICENSE README.md $(DIST)/$$d/ && \
		tar -C $(DIST) --owner=0 --group=0 --sort=name -czf $(DIST)/$$d.tar.gz $$d && rm -rf $(DIST)/$$d; \
	done
	cd $(DIST) && sha256sum *.tar.gz > sha256sums.txt
