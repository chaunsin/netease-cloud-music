# Copyright (c) 2024-2026 chaunsin
# SPDX-License-Identifier: MIT

export IMAGE_VERSION ?= latest
export IMAGE_NAME ?= chaunsin/ncmctl:$(IMAGE_VERSION)

EXE := $(if $(filter Windows_NT,$(OS)),.exe,)

CURRENT_BRANCH := $(shell git rev-parse --abbrev-ref HEAD 2>/dev/null)
BUILD_VERSION := $(or $(shell git describe --tags --exact-match 2>/dev/null),$(filter-out HEAD,$(CURRENT_BRANCH)))
COMMIT_HASH := $(shell git rev-parse --short=7 HEAD 2>/dev/null)
BUILD_TIME := $(shell date "+%Y-%m-%d %H:%M:%S%z")
LDFLAGS := -X 'main.Version=$(BUILD_VERSION)' -X 'main.Commit=$(COMMIT_HASH)' -X 'main.BuildTime=$(BUILD_TIME)' -s -w

GOLANGCI_LINT_VERSION_FILE := .golangci-version
GOLANGCI_LINT_CONFIG := .golangci.yaml
GOLANGCI_LINT_DIR ?= .
GOLANGCI_LINT ?= $(GOLANGCI_LINT_DIR)/golangci-lint$(EXE)
GOLANGCI_LINT_VERSION_RAW := $(strip $(shell [ -f "$(GOLANGCI_LINT_VERSION_FILE)" ] && tr -d '\r' < "$(GOLANGCI_LINT_VERSION_FILE)"))
GOLANGCI_LINT_VERSION := $(if $(GOLANGCI_LINT_VERSION_RAW),v$(patsubst V%,%,$(patsubst v%,%,$(GOLANGCI_LINT_VERSION_RAW))),)

.DEFAULT_GOAL := help

.PHONY: help build install buildinfo lint-install lint-version lint-check fmt lint lintfix test test-qinglong test-live check build-image push-image login task

help: ## 显示可用命令与常用变量
	@[ -t 1 ] && [ -z "$$NO_COLOR" ] && tty=1 || tty=0; \
	printf '%s\n\n' "用法: make <target> [VAR=value]"; \
	awk -v tty="$$tty" ' \
		BEGIN { \
			if (tty == 1) { c = "\033[36m"; b = "\033[1m"; r = "\033[0m" } \
			else { c = ""; b = ""; r = "" } \
		} \
		/^##@ / { printf "\n%s%s:%s\n", b, substr($$0, 5), r; next } \
		/^[a-zA-Z0-9_-]+:.*## / { \
			colon = index($$0, ":"); \
			if (substr($$0, colon + 1, 1) == "=") next; \
			doc = index($$0, "## "); \
			target = substr($$0, 1, colon - 1); \
			desc = substr($$0, doc + 3); \
			printf "  %s%-16s%s %s\n", c, target, r, desc \
		}' $(MAKEFILE_LIST); \
	printf '\n%s\n' "常用变量 (当前值):"; \
	printf '  %-18s %s\n' \
		"IMAGE_VERSION" "$(IMAGE_VERSION)" \
		"IMAGE_NAME" "$(IMAGE_NAME)" \
		"GOLANGCI_LINT_DIR" "$(GOLANGCI_LINT_DIR)" \
		"GOLANGCI_LINT" "$(GOLANGCI_LINT)"

##@ 构建与安装

build: buildinfo ## 编译本地可执行文件 ncmctl
	CGO_ENABLED=0 go build -ldflags "$(LDFLAGS)" -o ncmctl$(EXE) ./cmd/ncmctl

install: buildinfo ## 安装 ncmctl 到 GOBIN / GOPATH/bin
	CGO_ENABLED=0 go install -ldflags "$(LDFLAGS)" ./cmd/ncmctl

buildinfo: ## 打印当前版本、分支、提交哈希和构建时间
	@echo "Current Version: $(BUILD_VERSION)"
	@echo "Current Branch: $(CURRENT_BRANCH)"
	@echo "Current Commit Hash: $(COMMIT_HASH)"
	@echo "Current Build Time: $(BUILD_TIME)"

##@ 格式化与静态检查（版本由 .golangci-version 锁定）

lint-install: ## 安装 .golangci-version 指定版本到 GOLANGCI_LINT_DIR（默认 ./golangci-lint）
	@if [ -z "$(GOLANGCI_LINT_VERSION)" ]; then \
		echo "missing or empty $(GOLANGCI_LINT_VERSION_FILE)" >&2; \
		exit 1; \
	fi; \
	if $(MAKE) --no-print-directory lint-check >/dev/null 2>&1; then \
		echo "golangci-lint $(GOLANGCI_LINT_VERSION) already installed at $(GOLANGCI_LINT)"; \
		exit 0; \
	fi; \
	mkdir -p "$(GOLANGCI_LINT_DIR)"; \
	tmp=$$(mktemp) || exit 1; \
	trap 'rm -f "$$tmp"' EXIT; \
	curl -sSfL https://golangci-lint.run/install.sh -o "$$tmp" && \
	sh "$$tmp" -b "$(GOLANGCI_LINT_DIR)" "$(GOLANGCI_LINT_VERSION)" && \
	$(MAKE) --no-print-directory lint-check

lint-version: ## 查看当前项目使用的 golangci-lint 版本
	@bin=$$(command -v "$(GOLANGCI_LINT)" 2>/dev/null); \
	if [ -z "$$bin" ] || [ ! -f "$$bin" ] || [ ! -x "$$bin" ]; then \
		echo "golangci-lint not found: $(GOLANGCI_LINT)" >&2; \
		echo "run 'make lint-install' to install $(GOLANGCI_LINT_VERSION)" >&2; \
		exit 1; \
	fi; \
	"$$bin" --version

lint-check: ## 校验本地 golangci-lint 与 .golangci-version 是否一致
	@if [ -z "$(GOLANGCI_LINT_VERSION)" ]; then \
		echo "missing or empty $(GOLANGCI_LINT_VERSION_FILE)" >&2; \
		exit 1; \
	fi; \
	bin=$$(command -v "$(GOLANGCI_LINT)" 2>/dev/null); \
	if [ -z "$$bin" ] || [ ! -f "$$bin" ] || [ ! -x "$$bin" ]; then \
		echo "golangci-lint not found: $(GOLANGCI_LINT)" >&2; \
		echo "run 'make lint-install' to install $(GOLANGCI_LINT_VERSION)" >&2; \
		exit 1; \
	fi; \
	actual=$$("$$bin" version --short 2>/dev/null || "$$bin" --version 2>/dev/null | awk '{print $$4}'); \
	actual=$$(printf '%s\n' "$$actual" | head -n 1 | tr -d '\r' | sed 's/^[[:space:]]*//;s/[[:space:]]*$$//'); \
	if [ -z "$$actual" ]; then \
		echo "failed to detect golangci-lint version from $$bin" >&2; \
		exit 1; \
	fi; \
	case "$$actual" in \
		[0-9]*) actual="v$$actual" ;; \
		V[0-9]*) actual="v$${actual#V}" ;; \
	esac; \
	if [ "$$actual" != "$(GOLANGCI_LINT_VERSION)" ]; then \
		echo "golangci-lint version mismatch" >&2; \
		echo "expected: $(GOLANGCI_LINT_VERSION)" >&2; \
		echo "actual:   $$actual" >&2; \
		echo "run 'make lint-install' to install $(GOLANGCI_LINT_VERSION)" >&2; \
		exit 1; \
	fi

fmt: lint-check ## 使用锁定版本格式化代码（非普通 gofmt，会修改源码）
	@"$(GOLANGCI_LINT)" fmt -c "$(GOLANGCI_LINT_CONFIG)" ./...

lint: lint-check ## 只读静态检查（执行前自动校验版本）
	@"$(GOLANGCI_LINT)" run -c "$(GOLANGCI_LINT_CONFIG)" ./...

lintfix: lint-check ## 自动修复并检查（可能改动大量文件，执行后需检查 git diff）
	@"$(GOLANGCI_LINT)" run -c "$(GOLANGCI_LINT_CONFIG)" --fix ./...

##@ 测试与组合检查

test: test-qinglong ## 运行离线全量测试（含race检测、青龙脚本测试与 go test -race ./...，不含真实 API）
	go test -race ./...

test-qinglong: ## 运行青龙面板安装与任务脚本测试
	bash script/qinglong/tests/install_test.sh
	bash script/qinglong/tests/task_test.sh

test-live: ## 启用依赖本地 Cookie 的真实 API 测试（需明确授权，有真实网络/账号副作用）
	NCMCTL_RUN_LIVE_TESTS=1 go test -count=1 -v ./api/eapi ./api/weapi

check: fmt lintfix test ## 依次执行 fmt、lintfix、test（包含自动修改源码）

##@ Docker

build-image: ## 构建 Docker 镜像
	DOCKER_BUILDKIT=1 docker build --progress=plain -t "$(IMAGE_NAME)" -f Dockerfile .

push-image: ## 推送镜像到 Docker Hub
	docker push "$(IMAGE_NAME)"

# 当使用 docker 部署时，如果没有登录账号则需要先登录
login: ## 启动 Docker 容器并扫码登录（挂载 ./data:/root）
	docker run --rm -it -v ./data:/root "$(IMAGE_NAME)" /app/ncmctl login qrcode

# 运行服务，注意挂载的目录和登录挂载的目录要一致
task: ## 使用 IMAGE_VERSION（默认 latest）启动真实账号任务容器（挂载 ./data:/root）
	docker run -it -d -v ./data:/root "$(IMAGE_NAME)" /app/ncmctl task --sign --scrobble
	#docker-compose up -d
