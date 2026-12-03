.PHONY: build clean wasm wasm-exec

# The Go toolchain the committed gottp.wasm is built with. With -trimpath and
# -buildvcs=false the build is reproducible: the same toolchain gives the same
# bytes on any machine and checkout path, and CI rebuilds it to check that the
# committed file isn't stale. Change it (and rebuild) to move to a new Go.
export GOTOOLCHAIN := go1.25.3

# Go installation path (the pinned toolchain's)
GO := go
GOROOT := $(shell GOTOOLCHAIN=$(GOTOOLCHAIN) go env GOROOT)
WASM_FLAGS := -trimpath -buildvcs=false

# GOTTP_VERSION is the gottp version the editor stamps approvals with
# (bridge.Version). Left empty, the build is a development build, which, as
# the gottp command, shows an approval's diff but refuses to approve. The
# committed gottp.wasm is a development build; a release sets it:
#   make -C editor wasm GOTTP_VERSION=v1.2.3
GOTTP_VERSION ?=
VERSION_FLAGS := $(if $(GOTTP_VERSION),-ldflags "-X github.com/roc-ops/gottp/editor/wasm/bridge.Version=$(GOTTP_VERSION)")

# Output directory
OUTPUT_DIR := .
WASM_FILE := gottp.wasm
WASM_EXEC := wasm_exec.js

build: wasm-exec
	@echo "Ensuring dependencies are up to date..."
	cd wasm && $(GO) mod tidy
	$(MAKE) wasm
	@echo "Build complete: $(WASM_FILE)"

# wasm builds gottp.wasm alone, reproducibly (what CI checks).
wasm:
	@echo "Building GoTTP WASM module with $(GOTOOLCHAIN)..."
	cd wasm && GOOS=js GOARCH=wasm $(GO) build $(WASM_FLAGS) $(VERSION_FLAGS) -o ../$(WASM_FILE) .

wasm-exec:
	@echo "Copying wasm_exec.js..."
	@if [ -f "$(GOROOT)/lib/wasm/wasm_exec.js" ]; then \
		cp "$(GOROOT)/lib/wasm/wasm_exec.js" "$(OUTPUT_DIR)/$(WASM_EXEC)"; \
		echo "Copied wasm_exec.js from $(GOROOT)/lib/wasm/"; \
	elif [ -f "$(GOROOT)/misc/wasm/wasm_exec.js" ]; then \
		cp "$(GOROOT)/misc/wasm/wasm_exec.js" "$(OUTPUT_DIR)/$(WASM_EXEC)"; \
		echo "Copied wasm_exec.js from $(GOROOT)/misc/wasm/"; \
	else \
		echo "Error: wasm_exec.js not found in Go installation at $(GOROOT)"; \
		echo "Checked locations:"; \
		echo "  - $(GOROOT)/lib/wasm/wasm_exec.js"; \
		echo "  - $(GOROOT)/misc/wasm/wasm_exec.js"; \
		echo "Please ensure Go is properly installed."; \
		exit 1; \
	fi

clean:
	@echo "Cleaning build artifacts..."
	rm -f $(WASM_FILE) $(WASM_EXEC)
	@echo "Clean complete"

help:
	@echo "GoTTP Editor Build System"
	@echo ""
	@echo "Targets:"
	@echo "  build      - Build WASM module and copy wasm_exec.js"
	@echo "  wasm       - Build gottp.wasm only, reproducibly (as CI checks it)"
	@echo "  wasm-exec  - Copy wasm_exec.js from Go installation"
	@echo "  clean      - Remove build artifacts"
	@echo "  help       - Show this help message"

