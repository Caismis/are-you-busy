# Windows 客户端构建/校验入口。
#
# 用法：
#   source /workspace/attention-gateway/env.sh
#   make -C /workspace/attention-gateway/clients/windows check
#
# 容器里只能交叉编译，不能运行 Windows 二进制。

GO      ?= go
VERSION ?= $(shell git describe --tags --always 2>/dev/null || echo dev)
OUT     ?= agw-agent.exe

.PHONY: all build check test vet fmt clean

all: check

build:
	GOOS=windows GOARCH=amd64 $(GO) build -trimpath \
		-ldflags "-s -w -X github.com/attention-gateway/client-windows/internal/config.VersionString=$(VERSION)" -o $(OUT) ./cmd/agw-agent

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...
	GOOS=windows $(GO) vet ./...

check: test vet
	GOOS=windows GOARCH=amd64 $(GO) build ./...
	GOOS=windows GOARCH=arm64 $(GO) build ./...

fmt:
	gofmt -w .

clean:
	rm -f $(OUT) agw-agent