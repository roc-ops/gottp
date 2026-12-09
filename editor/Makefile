.PHONY: build clean wasm wasm-exec help

# gottp.wasm and wasm_exec.js are build products: they are not committed
# (#425). CI and the Pages deploy build them; locally, run `make -C editor
# build` (or `make -C editor wasm` after an engine or bridge change).
#
# The Go toolchain gottp.wasm is built with. With -trimpath and
# -buildvcs=false the build is reproducible: the same toolchain gives the same
# bytes on any machine and checkout path. Change it to move to a new Go.
export GOTOOLCHAIN := go1.25.3

# editor/wasm is a module of its own, with a replace for the engine in this
# checkout; the root go.work (the root and cmd/gottp) isn't for it.
export GOWORK := off

# Go installation path (the pinned toolchain's)
GO := go
GOROOT := $(shell GOTOOLCHAIN=$(GOTOOLCHAIN) go env GOROOT)
WASM_FLAGS := -trimpath -buildvcs=false
# -s -w drop the symbol table and DWARF (the wasm name section): about 2%
# smaller. Go's own panic traces keep their function names.
STRIP_LDFLAGS := -s -w

# GOTTP_VERSION is the gottp version the editor stamps approvals with
# (bridge.Version). Left empty, the build is a development build, which, as
# the gottp command, shows an approval's diff but refuses to approve. A local
# build is a development build unless you set it; the Pages deploy sets it to
# the release tag on the commit it deploys:
#   make -C editor wasm GOTTP_VERSION=v1.2.3
GOTTP_VERSION ?=
LDFLAGS := $(STRIP_LDFLAGS)$(if $(GOTTP_VERSION), -X github.com/roc-ops/gottp/editor/wasm/bridge.Version=$(GOTTP_VERSION))

# Output directory
OUTPUT_DIR := .
WASM_FILE := gottp.wasm
WASM_EXEC := wasm_exec.js

build: wasm-exec
	@echo "Ensuring dependencies are up to date..."
	cd wasm && $(GO) mod tidy
	$(MAKE) wasm
	@echo "Build complete: $(WASM_FILE)"

# wasm builds gottp.wasm alone, reproducibly.
wasm:
	@echo "Building GoTTP WASM module with $(GOTOOLCHAIN)..."
	cd wasm && GOOS=js GOARCH=wasm $(GO) build $(WASM_FLAGS) -ldflags "$(LDFLAGS)" -o ../$(WASM_FILE) .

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
	@echo "  wasm       - Build gottp.wasm only, reproducibly"
	@echo "  wasm-exec  - Copy wasm_exec.js from Go installation"
	@echo "  clean      - Remove build artifacts"
	@echo "  help       - Show this help message"

