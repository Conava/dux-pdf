BINARY_NAME=dpdf
SOURCE_DIR=cmd/$(BINARY_NAME)
BUILD_DIR=bin
SHELL_SRC=../quickshell
EMBED_DIR=internal/shellembed/dist
LICENSES=$(BUILD_DIR)/THIRD_PARTY_LICENSES

GO=go

# A source archive has no .git. scripts/source-tarball.sh writes its VERSION and COMMIT into this file.
-include ../version.mk
BASE_VERSION=$(or $(shell git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//'),0.1.0)
COMMIT_COUNT=$(shell git rev-list --count HEAD 2>/dev/null || echo "0")
COMMIT_HASH=$(shell git rev-parse --short=8 HEAD 2>/dev/null || echo "unknown")
VERSION?=$(BASE_VERSION)+git$(COMMIT_COUNT).$(COMMIT_HASH)
BUILD_TIME?=$(shell date -u '+%Y-%m-%d_%H:%M:%S')
COMMIT?=$(COMMIT_HASH)

BUILD_LDFLAGS=-ldflags='-s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME) -X main.Commit=$(COMMIT)'

.PHONY: all build dev qtruntime clean-qtruntime sync-shell clean test test-race fmt vet lint deps help

all: build

# QTRUNTIME=1 builds the runtime from the dux-qt-runtime submodule and embeds it in the binary.
# With the default QTRUNTIME=0 the binary loads an installed libdux-qt-runtime.so.0 at runtime.
QTRUNTIME ?= 0
QTRUNTIME_SRC ?= ../dux-qt-runtime
QTRUNTIME_BUILD ?= build/dux-qt-runtime
QTRUNTIME_LIB = $(QTRUNTIME_BUILD)/src/libdux-qt-runtime.so.0
QTRUNTIME_EMBED_DIR = internal/qtruntimeembed/lib
ifeq ($(QTRUNTIME),0)
QTRUNTIME_DEP =
QTRUNTIME_TAG =
QTRUNTIME_LICENSES =
else
QTRUNTIME_DEP = qtruntime
QTRUNTIME_TAG = withqtruntime
QTRUNTIME_LICENSES = --qtruntime
endif

qtruntime:
	@test -f $(QTRUNTIME_SRC)/CMakeLists.txt || { echo "dux-qt-runtime missing: run git submodule update --init"; exit 1; }
	@test -f $(QTRUNTIME_BUILD)/build.ninja || cmake -S $(QTRUNTIME_SRC) -B $(QTRUNTIME_BUILD) -GNinja -DCMAKE_BUILD_TYPE=Release -DDUX_QT_BASE_COMPAT=OFF \
		-DDISTRIBUTOR=$(BINARY_NAME)-source -DGIT_REVISION=$$(git -C $(QTRUNTIME_SRC) rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
	cmake --build $(QTRUNTIME_BUILD)
	@mkdir -p $(QTRUNTIME_EMBED_DIR)
	@strip --strip-unneeded -o $(QTRUNTIME_EMBED_DIR)/libdux-qt-runtime.so.0 $(QTRUNTIME_LIB)
	@sha256sum $(QTRUNTIME_EMBED_DIR)/libdux-qt-runtime.so.0 | cut -c1-16 > $(QTRUNTIME_EMBED_DIR)/.dankrev

clean-qtruntime:
	@rm -rf $(QTRUNTIME_BUILD)

# tar -h follows the DCommon symlink into the submodule, go:embed rejects symlinks. Tests and scripts are left out.
sync-shell:
	@test -f $(SHELL_SRC)/DCommon/Widgets/DIcon.qml || { echo "DCommon missing: run git submodule update --init"; exit 1; }
	@rm -rf $(EMBED_DIR)
	@mkdir -p $(EMBED_DIR)
	@tar -C $(SHELL_SRC) --exclude=.qmlls.ini -chf - . | tar -C $(EMBED_DIR) -xf -
	@rm -rf $(EMBED_DIR)/scripts $(EMBED_DIR)/tests
	@cd $(EMBED_DIR) && find . -type f -print0 | LC_ALL=C sort -z | xargs -0 sha256sum | sha256sum | cut -c1-16 > .dankrev

# The license list is written here and not by install: it has to match this binary, and an install as root may have no Go.
build: sync-shell $(QTRUNTIME_DEP)
	@mkdir -p $(BUILD_DIR)
	@rm -f $(LICENSES)
	CGO_ENABLED=0 $(GO) build -tags 'withshell $(QTRUNTIME_TAG)' $(BUILD_LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./$(SOURCE_DIR)
	@GO="$(GO)" ../scripts/third-party-licenses.sh $(QTRUNTIME_LICENSES) > $(LICENSES).tmp
	@mv $(LICENSES).tmp $(LICENSES)
	@echo "Build complete: $(BUILD_DIR)/$(BINARY_NAME)"

dev: $(QTRUNTIME_DEP)
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 $(GO) build -tags '$(QTRUNTIME_TAG)' -ldflags='-X "main.sourceUI=$(CURDIR)/$(SHELL_SRC)"' -o $(BUILD_DIR)/$(BINARY_NAME) ./$(SOURCE_DIR)

clean:
	@rm -rf $(BUILD_DIR) $(EMBED_DIR) $(QTRUNTIME_EMBED_DIR)

# Without it go test ends a package after 10 minutes, which a slow machine can need.
TEST_FLAGS = -timeout=30m

test:
	CGO_ENABLED=0 $(GO) test $(TEST_FLAGS) ./...

# The race detector needs cgo, and with it a C compiler. PART=1 to 5 runs one of five parts that take about as long.
# The tests of session are split by name: those that start with TestA, and all others.
RACE_PART_1 = -run '^TestA' ./internal/session
RACE_PART_2 = -skip '^TestA' ./internal/session
RACE_PART_3 = ./internal/backend ./internal/engine ./internal/redact
RACE_PART_4 = ./internal/e2e ./internal/appearance
RACE_PART_5 = $(filter-out ./internal/session $(RACE_PART_3) $(RACE_PART_4),$(patsubst $(shell $(GO) list -m)/%,./%,$(shell $(GO) list ./...)))
RACE_PART_ = ./...

test-race:
	CGO_ENABLED=1 $(GO) test -race $(TEST_FLAGS) $(RACE_PART_$(PART))

fmt:
	gofmt -s -w .

vet:
	CGO_ENABLED=0 $(GO) vet ./...

lint:
	@out="$$(gofmt -s -l .)"; [ -z "$$out" ] || { echo "not gofmt clean (run make fmt):"; echo "$$out"; exit 1; }
	CGO_ENABLED=0 $(GO) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0 run

deps:
	$(GO) mod tidy
	$(GO) mod download

help:
	@echo "Targets: build dev qtruntime clean-qtruntime sync-shell clean test test-race fmt vet lint deps"
	@echo "QTRUNTIME=1 embeds dux-qt-runtime from the submodule; by default $(BINARY_NAME) needs an installed dux-qt-runtime"
