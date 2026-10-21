IMAGE := docker.io/library/golang:1.27.2
PODMAN := podman run --rm --userns=keep-id -e HOME=/tmp/home -e GOMODCACHE=/gomod -e GOCACHE=/gocache -e CGO_ENABLED=0 \
	-v $(CURDIR):/src -w /src -v cc-resume-gomod:/gomod -v cc-resume-gocache:/gocache
GO := $(PODMAN) $(IMAGE) go

PKG ?= ./...
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
TARGETS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64
.PHONY: build test race vet lint crossvet release tidy fmt install clean

build:
	$(GO) build -trimpath -ldflags "$(LDFLAGS)" -o bin/cc-resume .

test:
	$(GO) test $(PKG) $(TESTARGS)

# race runs the tests under the race detector, which needs cgo (the image ships gcc).
race:
	$(PODMAN) -e CGO_ENABLED=1 $(IMAGE) go test -race -count=1 ./... $(TESTARGS)

vet:
	$(GO) vet ./...

# lint runs golangci-lint (.golangci.yml) for every OS the release targets.
LINT_IMAGE := docker.io/golangci/golangci-lint:v2.15.0
lint:
	@for os in linux darwin windows; do echo "lint $$os"; \
		$(PODMAN) -e GOLANGCI_LINT_CACHE=/gocache/lint -e GOOS=$$os $(LINT_IMAGE) golangci-lint run ./... || exit 1; \
	done

# crossvet vets every release target and compiles the tests of the non-Linux
# ones, so unix-only code outside *_unix.go files breaks the build here.
crossvet:
	@for t in $(TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; echo "vet $$os/$$arch"; \
		$(PODMAN) -e GOOS=$$os -e GOARCH=$$arch $(IMAGE) go vet ./... || exit 1; \
	done
	@for t in $(filter-out linux/%,$(TARGETS)); do \
		os=$${t%/*}; arch=$${t#*/}; echo "test build $$os/$$arch"; \
		$(PODMAN) -e GOOS=$$os -e GOARCH=$$arch $(IMAGE) go test -count=1 -exec /bin/true ./... >/dev/null || exit 1; \
	done

# release writes static binaries for every target and SHA256SUMS into dist/.
release:
	rm -rf dist
	mkdir -p dist
	@for t in $(TARGETS); do \
		os=$${t%/*}; arch=$${t#*/}; ext=; \
		if [ $$os = windows ]; then ext=.exe; fi; \
		out=dist/cc-resume_$${os}_$${arch}$$ext; echo "build $$out"; \
		$(PODMAN) -e GOOS=$$os -e GOARCH=$$arch $(IMAGE) go build -trimpath -ldflags "$(LDFLAGS)" -o $$out . || exit 1; \
	done
	cd dist && sha256sum cc-resume_* > SHA256SUMS

fmt:
	podman run --rm --userns=keep-id -e HOME=/tmp/home -v $(CURDIR):/src -w /src $(IMAGE) gofmt -w .

tidy:
	$(GO) mod tidy

install: build
	install -Dm755 bin/cc-resume $(HOME)/.local/bin/cc-resume

clean:
	rm -rf bin dist
