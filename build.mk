GO ?= go
YARN_UI = $(YARN) --cwd="$(UI)"
ifeq ($(origin YARN),undefined)
ifeq ($(IN_NIX_SHELL),)
YARN := corepack yarn
# Corepack reads package.json before Yarn can handle --cwd.
YARN_UI = cd "$(UI)" && $(YARN)
endif
endif
YARN ?= yarn

GOROOT ?= $(shell $(GO) env GOROOT)
TOOLS ?= ./tools
PUBLIC_DIR ?= $(UI)/public

MIN_GO_VERSION ?= 1.27
WASM_API_VER ?= $(shell cat ./cmd/wasm/api-version.txt)

define build_wasm_worker
	@echo ":: Building WebAssembly worker '$(1)' ..."
	GOOS=js GOARCH=wasm $(GO) build -buildvcs=false -ldflags "-s -w" -trimpath \
		$(2) -o $(PUBLIC_DIR)/wasm/$(1)@$(WASM_API_VER).wasm ./cmd/wasm/$(1)
endef

define check_tool
	@if ! command -v $(1) >/dev/null 2>&1 ; then\
		echo "ERROR: '$(1)' binary not found. Please ensure that tool is installed or specify binary path with '$(2)' variable." && \
		exit 1; \
	fi;
endef

.PHONY: clean
clean:
	@echo ":: Cleanup..." && rm -rf $(TARGET) && rm -rf $(UI)/build

.PHONY:check-go
check-go:
	$(call check_tool,$(GO),'GO')
	@if [ "$$(printf '%s\n' "$$($(GO) version)" $(MIN_GO_VERSION) | sort -V | head -n1)" != $(MIN_GO_VERSION) ]; then \
		echo "Error: Go version should be $(MIN_GO_VERSION) or above"; \
		exit 1; \
	fi

.PHONY: imports-index
imports-index:
	@echo ":: Generating Go imports index..." && \
	$(GO) run ./tools/pkgindexer imports -o $(UI)/public/data/imports.json $(OPTS)

.PHONY: go-index
go-index:
	@echo ":: Generating Go symbols index..." && \
	$(GO) run ./tools/pkgindexer index -o $(UI)/public/data/go-index.json $(OPTS)

.PHONY:check-yarn
check-yarn:
	$(call check_tool,$(firstword $(YARN)),YARN)

.PHONY:preinstall
preinstall:
	@echo ":: Checking and installing dependencies..." && \
	$(YARN_UI) install

.PHONY:build-server
build-server:
	@echo ":: Building server..." && \
	$(GO) build -o $(TARGET)/playground $(PKG)

.PHONY:build-ui
build-ui:
	@echo ":: Building UI..." && \
	$(YARN_UI) build

.PHONY: wasm_exec.js
wasm_exec.js:
	@cp "$(GOROOT)/lib/wasm/wasm_exec.js" $(UI)/src/lib/go/wasm_exec.js

.PHONY:build-webworker
analyzer.wasm:
	$(call build_wasm_worker,analyzer)

.PHONY:wasm
wasm: wasm_exec.js analyzer.wasm 

.PHONY: build
build: check-go check-yarn clean preinstall gen build-server wasm go-index imports-index build-ui
	@echo ":: Copying assets..." && \
	cp -rfv ./data $(TARGET)/data && \
	mv -v $(UI)/build $(TARGET)/public && \
	echo ":: Build done - $(TARGET)"

# WASM and generated JSON files are build on CI outside of Docker to speedup build.
.PHONY: ci-assets
ci-assets: wasm go-index imports-index

.PHONY:gen
gen:
	@find . -name 'generate.go' -exec go generate -v {} \;
