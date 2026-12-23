VERSION ?= 0.4.0
LDFLAGS := -s -w -X github.com/Mankvis/octobackup/internal/version.Number=$(VERSION)
BINARY := bin/octobackup

.PHONY: webui build test vet docker clean

webui:
	cd web && npm ci && npm run build

build: webui
	mkdir -p bin
	CGO_ENABLED=0 go build -tags webui -trimpath -ldflags="$(LDFLAGS)" -o $(BINARY) ./cmd/octobackup

test:
	go test -race -count=1 ./...
	go test -tags webui -race -count=1 ./...

vet:
	go vet ./...
	go vet -tags webui ./...

docker:
	docker build -f deploy/Dockerfile --build-arg VERSION=$(VERSION) -t octobackup:$(VERSION) .

clean:
	rm -rf bin
