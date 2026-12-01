VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
GOFLAGS := CGO_ENABLED=0
LDFLAGS := -ldflags "-s -w -X main.version=$(VERSION)"

.PHONY: test agent server all clean vet image

all: agent server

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
	rm -rf bin

image:
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t zeitly:$(VERSION) .
