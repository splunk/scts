package sctsapi

// Run make generate-sctsapi to fetch the OpenAPI spec and regenerate this package.

//go:generate go tool oapi-codegen -config cfg.yml openapi.json
