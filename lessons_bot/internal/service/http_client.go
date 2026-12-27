package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

const maxServiceResponseBytes = 4 << 20

type HTTPClient struct {
	baseURL string
	token string
	client *http.Client
}

type RemoteError struct {
	Status int
	Code string
	Message string
}

func (e *RemoteError) Error() string {
	if e.Message != "" { return fmt.Sprintf("remote service returned HTTP %d (%s): %s", e.Status, e.Code, e.Message) }
	return fmt.Sprintf("remote service returned HTTP %d (%s)", e.Status, e.Code)
}

func NewHTTPClient(baseURL, internalToken string, timeout time.Duration) (*HTTPClient, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token := strings.TrimSpace(internalToken)
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return nil, fmt.Errorf("invalid internal service base URL")
	}
	if token == "" { return nil, fmt.Errorf("internal service token is required") }
	if timeout <= 0 { timeout = 10 * time.Second }
	return &HTTPClient{
		baseURL: baseURL, token: token,
		client: &http.Client{Timeout: timeout, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }},
	}, nil
}

// doJSON retries only GET/HEAD requests. Mutations are never retried implicitly;
// callers may supply Idempotency-Key when their endpoint defines idempotent replay.
func (c *HTTPClient) doJSON(ctx context.Context, method, path string, input, output any, idempotencyKey string) error {
	if c == nil || c.client == nil { return errors.New("internal HTTP client is not configured") }
	if ctx == nil { return errors.New("request context must not be nil") }
	var payload []byte
	var err error
	if input != nil {
		payload, err = json.Marshal(input)
		if err != nil { return fmt.Errorf("encode internal request: %w", err) }
	}
	safeRetry := method == http.MethodGet || method == http.MethodHead
	attempts := 1
	if safeRetry { attempts = 3 }
	for attempt := 0; attempt < attempts; attempt++ {
		var body io.Reader
		if input != nil { body = bytes.NewReader(payload) }
		req, reqErr := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
		if reqErr != nil { return fmt.Errorf("create internal request: %w", reqErr) }
		req.Header.Set("Accept", "application/json")
		req.Header.Set("X-Internal-Service-Token", c.token)
		if input != nil { req.Header.Set("Content-Type", "application/json") }
		if idempotencyKey != "" { req.Header.Set("Idempotency-Key", idempotencyKey) }

		resp, callErr := c.client.Do(req)
		if callErr != nil {
			if ctx.Err() != nil { return ctx.Err() }
			if !safeRetry || attempt+1 == attempts { return fmt.Errorf("internal service request failed: %w", sanitizeNetworkError(callErr)) }
			if !waitContext(ctx, retryDelay(attempt)) { return ctx.Err() }
			continue
		}
		responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxServiceResponseBytes+1))
		resp.Body.Close()
		if readErr != nil {
			if ctx.Err() != nil { return ctx.Err() }
			if !safeRetry || attempt+1 == attempts { return fmt.Errorf("read internal service response: %w", readErr) }
			if !waitContext(ctx, retryDelay(attempt)) { return ctx.Err() }
			continue
		}
		if len(responseBody) > maxServiceResponseBytes { return errors.New("internal service response exceeds size limit") }
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			if output == nil || resp.StatusCode == http.StatusNoContent || len(bytes.TrimSpace(responseBody)) == 0 { return nil }
			if err := json.Unmarshal(responseBody, output); err != nil { return fmt.Errorf("decode internal service response: %w", err) }
			return nil
		}
		if safeRetry && isRetryableStatus(resp.StatusCode) && attempt+1 < attempts {
			if !waitContext(ctx, retryDelay(attempt)) { return ctx.Err() }
			continue
		}
		if output != nil && resp.StatusCode == http.StatusConflict {
			_ = json.Unmarshal(responseBody, output)
		}
		return mapRemoteError(resp.StatusCode, responseBody)
	}
	return errors.New("internal service request exhausted retries")
}

func mapRemoteError(status int, body []byte) error {
	var payload struct { Code string `json:"code"`; Error string `json:"error"`; Message string `json:"message"` }
	_ = json.Unmarshal(body, &payload)
	message := payload.Message
	if message == "" { message = payload.Error }
	remote := &RemoteError{Status: status, Code: payload.Code, Message: message}
	switch {
	case status == http.StatusNotFound: return fmt.Errorf("%w: %v", models.ErrNotFound, remote)
	case status == http.StatusConflict:
		switch strings.ToLower(payload.Code) {
		case "invalid_state": return fmt.Errorf("%w: %v", models.ErrInvalidState, remote)
		case "active_course": return fmt.Errorf("%w: %v", models.ErrActiveCourse, remote)
		case "no_curator": return fmt.Errorf("%w: %v", models.ErrNoCurator, remote)
		case "legacy_progress": return fmt.Errorf("%w: %v", models.ErrLegacyProgress, remote)
		case "no_previous_question": return fmt.Errorf("%w: %v", models.ErrNoPreviousQuestion, remote)
		case "no_next_question": return fmt.Errorf("%w: %v", models.ErrNoNextQuestion, remote)
		default: return fmt.Errorf("%w: %v", models.ErrConflict, remote)
		}
	case status == http.StatusBadRequest || status == http.StatusUnprocessableEntity:
		return fmt.Errorf("%w: %v", models.ErrInvalidInput, remote)
	case status == http.StatusTooManyRequests:
		return fmt.Errorf("%w: %v", models.ErrRateLimited, remote)
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return fmt.Errorf("internal service authorization failed: %v", remote)
	default:
		return remote
	}
}

func isRetryableStatus(status int) bool {
	return status == http.StatusTooManyRequests || status >= 500
}

func retryDelay(attempt int) time.Duration {
	if attempt <= 0 { return 100 * time.Millisecond }
	if attempt == 1 { return 250 * time.Millisecond }
	return 500 * time.Millisecond
}

func waitContext(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select { case <-ctx.Done(): return false; case <-timer.C: return true }
}

func sanitizeNetworkError(err error) error {
	var netErr net.Error
	if errors.As(err, &netErr) { return fmt.Errorf("network/timeout error") }
	return fmt.Errorf("transport error")
}
