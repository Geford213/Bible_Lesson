package service

import (
	"context"
	"net/http"
)

// CheckReady checks a dependency's readiness endpoint. It never mutates remote state.
func (c *HTTPClient) CheckReady(ctx context.Context) error {
	return c.doJSON(ctx, http.MethodGet, "/health/ready", nil, nil, "")
}
