BINARY_NAME=dpdf
DESKTOP_ID=io.github.conava.DuxPdf
ICON_ID=dev.duxlabs.pdf
CORE_DIR=core
BUILD_DIR=$(CORE_DIR)/bin
SHELL_DIR=quickshell
ASSETS_DIR=assets
PREFIX ?= /usr/local
DESTDIR ?=
INSTALL_DIR=$(PREFIX)/bin
DATA_DIR=$(PREFIX)/share
ICON_DIR=$(DATA_DIR)/icons/hicolor/scalable/apps
APPLICATIONS_DIR=$(DATA_DIR)/applications
METAINFO_DIR=$(DATA_DIR)/metainfo
LICENSE_DIR ?= $(DATA_DIR)/licenses/$(BINARY_NAME)
LICENSES=$(BUILD_DIR)/THIRD_PARTY_LICENSES
QMLFORMAT ?= /usr/lib/qt6/bin/qmlformat
# find doesn't follow the DCommon symlink, so the submodule is left out
QML_FILES=$(shell find $(SHELL_DIR) -name '*.qml')
# only a FILE given to make counts, not one the environment happens to have
RUN_FILE=$(filter command line,$(origin FILE))

.PHONY: all build dev run clean check lint lint-go lint-qml lint-qml-format test test-go test-qml test-licenses test-race \
	headless headless-all fmt vet update-common update-qtruntime install uninstall dist help

all: build

build:
	@$(MAKE) -C $(CORE_DIR) build

dev:
	@$(MAKE) -C $(CORE_DIR) dev

# Windows that are open are never signalled: each closes by itself, so it can ask about unsaved changes.
run: dev
	@bin=$(abspath $(BUILD_DIR))/$(BINARY_NAME); unset DPDF_SOCKET; \
	"$$bin" kill || exit 1; \
	if [ -n "$(RUN_FILE)" ]; then \
		{ for i in $$(seq 100); do \
			"$$bin" ipc ui.open "paths=$$(realpath -ms -- "$$FILE")" >/dev/null 2>&1 && break; sleep 0.1; \
		done; } & \
	fi; \
	exec "$$bin" run -c $(CURDIR)/$(SHELL_DIR)

clean:
	@$(MAKE) -C $(CORE_DIR) clean

check: lint test test-race build

test: test-go test-qml test-licenses

test-go:
	@$(MAKE) -C $(CORE_DIR) test

test-qml:
	@for t in $(SHELL_DIR)/tests/*.test.js; do [ ! -e "$$t" ] || node "$$t" || exit 1; done

test-licenses:
	@scripts/third-party-licenses.test.sh

test-race:
	@$(MAKE) -C $(CORE_DIR) test-race

lint: lint-go lint-qml lint-qml-format

lint-go:
	@$(MAKE) -C $(CORE_DIR) lint

lint-qml:
	@./$(SHELL_DIR)/scripts/qmllint-entrypoints.sh

lint-qml-format:
	@command -v $(QMLFORMAT) >/dev/null || { echo "qmlformat (Qt 6) not found; set QMLFORMAT="; exit 127; }
	@out="$$(for f in $(QML_FILES); do $(QMLFORMAT) "$$f" | cmp -s - "$$f" || echo "$$f"; done)"; \
		[ -z "$$out" ] || { echo "not qmlformat clean (run make fmt):"; echo "$$out"; exit 1; }

headless: dev
	@scripts/headless/run.sh $(SCENARIO)

headless-all: dev
	@scripts/headless/sweep.sh

fmt:
	@$(MAKE) -C $(CORE_DIR) fmt
	@$(QMLFORMAT) -i $(QML_FILES)

vet:
	@$(MAKE) -C $(CORE_DIR) vet

update-common:
	git submodule update --remote --merge dux-qml-common

update-qtruntime:
	git submodule update --remote --merge dux-qt-runtime

install:
	@test -f $(BUILD_DIR)/$(BINARY_NAME) || { echo "$(BUILD_DIR)/$(BINARY_NAME) not found; run 'make' first"; exit 1; }
	@case "$$($(BUILD_DIR)/$(BINARY_NAME) version 2>/dev/null)" in "$(BINARY_NAME) dev "*) \
		echo "$(BUILD_DIR)/$(BINARY_NAME) is a development build, which needs this folder; run 'make' first"; exit 1;; esac
	@test -f $(LICENSES) || { echo "$(LICENSES) not found; run 'make' first"; exit 1; }
	@install -D -m 755 $(BUILD_DIR)/$(BINARY_NAME) $(DESTDIR)$(INSTALL_DIR)/$(BINARY_NAME)
	@install -D -m 644 $(ASSETS_DIR)/$(ICON_ID).svg $(DESTDIR)$(ICON_DIR)/$(ICON_ID).svg
	@install -D -m 644 $(ASSETS_DIR)/$(DESKTOP_ID).desktop $(DESTDIR)$(APPLICATIONS_DIR)/$(DESKTOP_ID).desktop
	@install -D -m 644 $(ASSETS_DIR)/$(DESKTOP_ID).metainfo.xml $(DESTDIR)$(METAINFO_DIR)/$(DESKTOP_ID).metainfo.xml
	@install -d $(DESTDIR)$(LICENSE_DIR)
	@install -m 644 LICENSE $(LICENSES) $(DESTDIR)$(LICENSE_DIR)
	@test -n "$(DESTDIR)" || gtk-update-icon-cache -q $(DATA_DIR)/icons/hicolor 2>/dev/null || true
	@test -n "$(DESTDIR)" || update-desktop-database -q $(APPLICATIONS_DIR) 2>/dev/null || true
	@echo "Installed. Launch with '$(BINARY_NAME)' or the desktop entry."

uninstall:
	@rm -f $(DESTDIR)$(INSTALL_DIR)/$(BINARY_NAME)
	@rm -f $(DESTDIR)$(ICON_DIR)/$(ICON_ID).svg
	@rm -f $(DESTDIR)$(APPLICATIONS_DIR)/$(DESKTOP_ID).desktop
	@rm -f $(DESTDIR)$(METAINFO_DIR)/$(DESKTOP_ID).metainfo.xml
	@rm -f $(DESTDIR)$(LICENSE_DIR)/LICENSE $(DESTDIR)$(LICENSE_DIR)/THIRD_PARTY_LICENSES
	@rmdir $(DESTDIR)$(LICENSE_DIR) 2>/dev/null || true
	@test -n "$(DESTDIR)" || gtk-update-icon-cache -q $(DATA_DIR)/icons/hicolor 2>/dev/null || true
	@test -n "$(DESTDIR)" || update-desktop-database -q $(APPLICATIONS_DIR) 2>/dev/null || true

# Release files in dist/: for each architecture what `make install` installs, a source archive that builds offline, and
# SHA256SUMS. The names follow `uname -m`.
DIST_ARCHES = amd64:x86_64 arm64:aarch64
dist:
	@test -n "$(VERSION)" || { echo "set VERSION, for example make dist VERSION=0.1.0"; exit 1; }
	@rm -rf dist
	@mkdir -p dist
	@for arch in $(DIST_ARCHES); do \
		stage="$(CURDIR)/dist/stage-$${arch##*:}"; \
		GOARCH=$${arch%%:*} $(MAKE) build QTRUNTIME=0 VERSION="$(VERSION)" $(if $(COMMIT),COMMIT="$(COMMIT)") || exit 1; \
		$(MAKE) install DESTDIR="$$stage" PREFIX=/usr || exit 1; \
		tar -C "$$stage" --owner=0 --group=0 -czf "dist/$(BINARY_NAME)-$(VERSION)-$${arch##*:}.tar.gz" usr || exit 1; \
		rm -rf "$$stage"; \
	done
	scripts/source-tarball.sh "dist/dux-pdf-$(VERSION).tar.gz" "dux-pdf-$(VERSION)" "$(VERSION)" $(COMMIT)
	cd dist && sha256sum *.tar.gz > SHA256SUMS

help:
	@echo "build            - Release build, UI embedded (QTRUNTIME=1 also embeds dux-qt-runtime)"
	@echo "dev              - Fast build without the embedded UI"
	@echo "run              - dev build, then run against quickshell/ with hot reload; FILE=x.pdf opens a file."
	@echo "                   Open windows are asked to close first and may ask about unsaved changes."
	@echo "check            - lint, test, test-race and build"
	@echo "lint             - lint-go, lint-qml and lint-qml-format"
	@echo "test             - test-go, test-qml and test-licenses"
	@echo "test-race        - Go tests under the race detector (needs a C compiler)"
	@echo "headless         - The app in a sandboxed nested compositor; SCENARIO= picks one"
	@echo "headless-all     - Every headless scenario"
	@echo "fmt vet clean"
	@echo "update-common    - Bump the dux-qml-common submodule"
	@echo "update-qtruntime - Bump the dux-qt-runtime submodule"
	@echo "install          - Binary, desktop entry, metainfo, icon and licenses under PREFIX=$(PREFIX)"
	@echo "uninstall        - Remove them"
	@echo "dist             - Release files in dist/, needs VERSION="
