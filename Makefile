.PHONY: all build run clean install deps

APP_NAME = MicMaxer2
APP_BUNDLE = $(APP_NAME).app

all: build

deps:
	go mod download
	go mod tidy

build: deps
	./build.sh

run: build
	open $(APP_BUNDLE)

clean:
	rm -rf $(APP_BUNDLE)
	go clean

install: build
	cp -r $(APP_BUNDLE) /Applications/
	@echo "$(APP_NAME) installed to /Applications/"

debug:
	go build -gcflags="all=-N -l" -o /tmp/MicMaxer2.debug .
	@echo "Debug binary: /tmp/MicMaxer2.debug"

debug-run: debug
	MICMAXER_TRACE=1 /tmp/MicMaxer2.debug

debug-live:
	./scripts/debug-live.sh

lldb-attach:
	./scripts/lldb-attach.sh

dev:
	go run .