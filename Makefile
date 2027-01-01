CORE ?= ../Desuwa-Core
OUT ?= build_assets/V2bX
VERSION ?= development
.PHONY: all vet test-binary
all:
	@mkdir -p "$(dir $(OUT))"
	VERSION="$(VERSION)" sh script/build-desuwa.sh "$(CORE)" build -o "$(OUT)"
vet:
	sh script/build-desuwa.sh "$(CORE)" vet
test-binary:
	@mkdir -p "$(dir $(OUT))"
	sh script/build-desuwa.sh "$(CORE)" test -o "$(OUT).test"

PAYLOAD ?= build_assets/vm
.PHONY: vm-payload
vm-payload:
	@mkdir -p "$(PAYLOAD)"
	VERSION="$(VERSION)" sh script/build-desuwa.sh "$(CORE)" build -o "$(PAYLOAD)/node"
	GOARCH=arm64 VERSION="$(VERSION)" sh script/build-desuwa.sh "$(CORE)" build -o "$(PAYLOAD)/arm64"
	CGO_ENABLED=0 sh script/build-desuwa.sh "$(CORE)" test -o "$(PAYLOAD)/unit"
	CGO_ENABLED=1 sh script/build-desuwa.sh "$(CORE)" test -race -o "$(PAYLOAD)/race"
	CGO_ENABLED=0 sh script/build-desuwa.sh "$(CORE)" extras "$(PAYLOAD)/extras"
