package sctsapi

// openapi.json is fetched from scts-api's public /openapi.json endpoint
// (not copied from its internal api/specs/v1.yaml) so this file never picks
// up internal-only comments. Run `make generate` to refresh it and
// regenerate this package.

//go:generate go tool oapi-codegen -config cfg.yml openapi.json
