CLI_BIN := bin/ces
SERVER_BIN := bin/ces-server
# 版本号以 git tag 为准（v0.1.2 -> 0.1.2），也可 make VERSION=0.1.3 覆盖。
# 没有 tag（浅克隆、源码包、CI 未 fetch tags）时退到 0.0.1，绝不把 commit 推号当版本号。
# 注意：main.go 里的默认值要跟 tag 一起改，go build 不经 ldflags 时用的就是它。
VERSION ?= $(or $(shell git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//'),0.0.1)
LDFLAGS := -s -w -X main.version=$(VERSION)
BIN_DIR ?= /usr/local/bin
PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64

.PHONY: build build-web build-cli build-server test test-web vet fmt check install-cli install-server release clean

build:
	$(MAKE) build-cli build-server

build-web:
	cd ces-server/web && pnpm build

build-cli:
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(CLI_BIN) ./ces-cli

build-server: build-web
	go build -trimpath -ldflags '$(LDFLAGS)' -o $(SERVER_BIN) ./ces-server

vet:
	go vet ./...

test:
	go test ./...

test-web:
	cd ces-server/web && pnpm test -- --run

check: vet test test-web

fmt:
	gofmt -w .

install-cli: build-cli
	install -m 0755 $(CLI_BIN) "$(BIN_DIR)/ces"
	@"$(BIN_DIR)/ces" version

install-server: build-server
	install -m 0755 $(SERVER_BIN) "$(BIN_DIR)/ces-server"

release:
	@mkdir -p dist
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=""; \
		if [ "$$os" = windows ]; then ext=.exe; fi; \
		echo "构建 dist/ces-$$os-$$arch$$ext"; \
		GOOS=$$os GOARCH=$$arch CGO_ENABLED=0 go build -trimpath \
			-ldflags '$(LDFLAGS)' -o dist/ces-$$os-$$arch$$ext ./ces-cli || exit 1; \
	done

clean:
	rm -rf bin dist .gocache .gomodcache .gotmp
