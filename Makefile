APP = find
BUILD_DIR = build
BIN = $(BUILD_DIR)/$(APP)

build:
	mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 GOOS=linux \
	go build -trimpath -tags nethttpomithttp2 \
	-ldflags="-s -w" -o $(BIN) .

compress: build
	upx --best --lzma $(BIN)

run:
	go run .

clean:
	rm -rf $(BUILD_DIR)

rebuild: clean build

.PHONY: build compress run clean rebuild
