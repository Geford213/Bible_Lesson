package sourcehttp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	RequestTimeout  = 8 * time.Second
	MaxResponseSize = 2 << 20
	userAgent       = "Quantum103-Telegramm-Bot/1.0"
)

var (
	ErrResponseTooLarge = errors.New("Bible source response exceeds the allowed size")
	ErrInvalidBaseURL   = errors.New("Bible source base URL must be an absolute HTTP(S) URL")
)

// NewHTTPClient returns the injected client or a default client with a bounded timeout.
// FetchJSON also applies a request-scoped timeout, including when a custom client is used.
func NewHTTPClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{Timeout: RequestTimeout}
}

// NormalizeBaseURL validates a source base URL and removes its trailing slash.
// A blank value selects fallback.
func NormalizeBaseURL(value, fallback string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = fallback
	}
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Scheme != "http" && parsed.Scheme != "https") ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return "", ErrInvalidBaseURL
	}
	return strings.TrimRight(parsed.String(), "/"), nil
}

// FetchJSON performs a bounded GET request and decodes a JSON response without
// exposing response bodies or transport details to callers.
func FetchJSON(ctx context.Context, client *http.Client, endpoint, provider string, destination any) error {
	if ctx == nil {
		return fmt.Errorf("%s: nil request context", provider)
	}
	requestCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(requestCtx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s: prepare HTTP request: %w", provider, err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", userAgent)

	if client == nil {
		client = NewHTTPClient(nil)
	}
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(requestCtx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
			return fmt.Errorf("%s: request canceled: %w", provider, context.Canceled)
		}
		if errors.Is(requestCtx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
			return fmt.Errorf("%s: request timed out: %w", provider, context.DeadlineExceeded)
		}
		return fmt.Errorf("%s: HTTP request failed", provider)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("%s: API returned HTTP %d", provider, response.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, MaxResponseSize+1))
	if err != nil {
		return fmt.Errorf("%s: read HTTP response failed", provider)
	}
	if len(body) > MaxResponseSize {
		return fmt.Errorf("%s: %w", provider, ErrResponseTooLarge)
	}
	if !utf8.Valid(body) {
		return fmt.Errorf("%s: response is not valid UTF-8", provider)
	}
	if err := json.Unmarshal(body, destination); err != nil {
		return fmt.Errorf("%s: API returned invalid JSON", provider)
	}
	return nil
}
