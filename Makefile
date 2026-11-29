SHELL := C:/Program Files/Git/bin/bash.exe

BINARY_NAME=RTLSDR
REMOTE_USER=root
REMOTE_HOST=raspberrypi5
REMOTE_PATH=/usr/bin/custom
GOOS=linux
GOARCH=arm64

.PHONY: build deploy clean all

all: build deploy

build:
	@echo "Building for $(GOOS)/$(GOARCH)..."
	GOOS=$(GOOS) GOARCH=$(GOARCH) go build -o $(BINARY_NAME) ./cmd
	@echo "Build complete: $(BINARY_NAME)"

deploy: build
	@echo "Deploying..."
	C:/Program Files/Git/usr/bin/scp.exe $(BINARY_NAME) $(REMOTE_USER)@$(REMOTE_HOST):$(REMOTE_PATH)/
	C:/Program Files/Git/usr/bin/ssh.exe $(REMOTE_USER)@$(REMOTE_HOST) "chmod +x $(REMOTE_PATH)/$(BINARY_NAME)"

clean:
	rm -f $(BINARY_NAME)