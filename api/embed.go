// Package api bevat de OpenAPI-beschrijving van de ClusterForge-API.
package api

import _ "embed"

// Spec is openapi.yaml, zoals de server hem meelevert (backlog 66).
//
//go:embed openapi.yaml
var Spec []byte
