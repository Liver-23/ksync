GO_VERSION := $(shell go version | cut -c 14- | cut -d' ' -f1)

###############################################################################
###                                  Build                                  ###
###############################################################################

build: ensure_version
	CGO_ENABLED=1 go build -mod=readonly -ldflags="-linkmode=external" -o ./build/ksync ./cmd/ksync/main.go

###############################################################################
###                                  Tests                                  ###
###############################################################################

test:
	docker build --platform linux/amd64 --no-cache -t ksync:test .

###############################################################################
###                                 Checks                                  ###
###############################################################################

ensure_version:
	@go version | grep -Eq 'go1\.(2[6-9]|[3-9][0-9])\.[0-9]+' || { \
		echo "❌  Please run Go v1.26+ (found: $$(go version); go.mod requires >= 1.26.2 for CELESTIA-CORE-V39)"; \
		exit 1; \
	}
