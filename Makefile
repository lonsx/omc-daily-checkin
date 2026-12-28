PLUGIN_ID ?= omc-daily-checkin
VERSION ?= 0.3.3
GOOS ?= $(shell go env GOOS)
GOARCH ?= $(shell go env GOARCH)
GO_LDFLAGS ?= -s -w -X main.pluginVersion=$(VERSION)
PLUGIN_EXT = $(if $(filter darwin,$(GOOS)),dylib,$(if $(filter windows,$(GOOS)),dll,so))

.PHONY: vet package-ext build package clean

package-ext:
	python3 -c 'import os,zipfile; d="browser-ext"; z=zipfile.ZipFile("assets/omc-doubao-helper.zip","w",zipfile.ZIP_DEFLATED); [z.write(os.path.join(d,f),arcname=f) for f in sorted(os.listdir(d)) if os.path.isfile(os.path.join(d,f))]; z.close()'

vet: package-ext
	go vet ./...

build: package-ext
	mkdir -p build
	CGO_ENABLED=1 GOOS=$(GOOS) GOARCH=$(GOARCH) go build -trimpath -buildmode=c-shared -ldflags "$(GO_LDFLAGS)" -o build/$(PLUGIN_ID)-v$(VERSION).$(PLUGIN_EXT) .
	rm -f build/$(PLUGIN_ID)-v$(VERSION).h

package: build
	cd build && zip -9 $(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip $(PLUGIN_ID)-v$(VERSION).$(PLUGIN_EXT)
	cd build && sha256sum $(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip > $(PLUGIN_ID)_$(VERSION)_$(GOOS)_$(GOARCH).zip.sha256

clean:
	rm -rf build
