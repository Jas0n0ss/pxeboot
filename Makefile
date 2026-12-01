BINARY := bin/pxeboot
VERSION ?= 0.1.0-dev
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build run serve test vet fetch docker release clean

build:
	CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o $(BINARY) ./cmd/pxeboot

run: build
	./$(BINARY) serve --http :8080 --dhcp-mode off --verbose

serve: build
	sudo ./$(BINARY) serve

test:
	go test ./...

vet:
	go vet ./...

fetch:
	./scripts/fetch-artifacts.sh

docker:
	docker build --build-arg VERSION=$(VERSION) -t pxeboot:$(VERSION) .

release:
	@mkdir -p dist
	GOOS=linux  GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/pxeboot-linux-amd64 ./cmd/pxeboot
	GOOS=linux  GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/pxeboot-linux-arm64 ./cmd/pxeboot
	GOOS=darwin GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/pxeboot-darwin-arm64 ./cmd/pxeboot
	GOOS=darwin GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/pxeboot-darwin-amd64 ./cmd/pxeboot
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)" -o dist/pxeboot-windows-amd64.exe ./cmd/pxeboot
	@ls -lh dist

clean:
	rm -rf bin dist
