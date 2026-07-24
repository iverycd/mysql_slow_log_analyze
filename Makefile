GO      := /Users/kay/sdk/go1.25.5/bin/go
BINARY  := mysql_slow_log_analyze
DIST    := dist
LDFLAGS := -s -w
GOFLAGS := -trimpath
ZIP     := zip

.PHONY: all build windows linux darwin test clean help

all: windows linux darwin ## 交叉编译全部平台到 dist/

# $(1)=GOOS $(2)=GOARCH
define build-target
	$(eval EXT := $(if $(filter windows,$(1)),.exe,))
	@mkdir -p $(DIST)/$(1)_$(2)
	CGO_ENABLED=0 GOOS=$(1) GOARCH=$(2) $(GO) build $(GOFLAGS) \
		-ldflags "$(LDFLAGS)" \
		-o $(DIST)/$(1)_$(2)/$(BINARY)$(EXT) .
	@echo "built $(DIST)/$(1)_$(2)/$(BINARY)$(EXT)"
	@rm -f $(DIST)/$(BINARY)_$(1)_$(2).zip
	cd $(DIST)/$(1)_$(2) && $(ZIP) -j -q ../$(BINARY)_$(1)_$(2).zip $(BINARY)$(EXT)
	@echo "packaged $(DIST)/$(BINARY)_$(1)_$(2).zip"
endef

build: ## 仅编译当前本机平台
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build $(GOFLAGS) -ldflags "$(LDFLAGS)" -o $(DIST)/$(BINARY) .

windows: ## 编译 Windows (amd64)
	$(call build-target,windows,amd64)

linux: ## 编译 Linux (amd64/arm64)
	$(call build-target,linux,amd64)
	$(call build-target,linux,arm64)

darwin: ## 编译 macOS (amd64/arm64)
	$(call build-target,darwin,amd64)
	$(call build-target,darwin,arm64)

test: ## 运行测试
	$(GO) test ./...

clean: ## 清理产物
	rm -rf $(DIST)

help: ## 显示帮助
	@grep -E '^[a-zA-Z_-]+:.*?## .*$$' $(MAKEFILE_LIST) | \
		awk 'BEGIN{FS=":.*?## "}{printf "  \033[36m%-10s\033[0m %s\n", $$1, $$2}'
