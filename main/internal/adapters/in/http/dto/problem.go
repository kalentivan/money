// Package dto содержит транспортные модели HTTP API v1.
package dto

// Problem — RFC 7807-подобное представление ошибки.
type Problem struct {
	Type      string `json:"type" example:"about:blank"`
	Title     string `json:"title" example:"Bad Request"`
	Status    int    `json:"status" example:"400"`
	Detail    string `json:"detail" example:"invalid request"`
	RequestID string `json:"request_id,omitempty" example:"7f0d4f0a-9c8c-4f2e-8c6a-3f1e2b6a9c11"`
	TraceID   string `json:"trace_id,omitempty" example:"00000000000000000000000000000001"`
}
