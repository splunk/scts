SCTS_API_URL ?= https://scts.dev.splunk.com

.PHONY: generate-sctsapi
generate-sctsapi:
	curl -fsSL $(SCTS_API_URL)/openapi.json | jq > internal/sctsapi/openapi.json
	go generate ./internal/sctsapi

.PHONY: lint
lint:
	 golangci-lint run ./...

.PHONY: install-hooks
install-hooks:
	@git config core.hooksPath .githooks
