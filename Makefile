.PHONY: build amd64 arm64
build: amd64 arm64

amd64 arm64:
	CGO_ENABLED=0 GOOS=linux GOARCH=$@ go build -trimpath -ldflags="-s -w" -o dist/agy-bot-linux-$@ .
