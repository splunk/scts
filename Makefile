SCTS_API_URL ?= https://scts.dev.splunk.com

.PHONY: generate
generate:
	curl -fsSL $(SCTS_API_URL)/openapi.json -o internal/scts/internal/sctsapi/openapi.json
	go generate ./...
