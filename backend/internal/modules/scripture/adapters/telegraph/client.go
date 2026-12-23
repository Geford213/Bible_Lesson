package telegraph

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

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

const (
	defaultAPIURL     = "https://api.telegra.ph"
	requestTimeout    = 20 * time.Second
	maxResponseBytes  = 1 << 20
	maxContentBytes   = 64 << 10
)

type Client struct {
	accessToken string
	apiURL      string
	httpClient  *http.Client
}

type createPageResponse struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error"`
	Result struct {
		URL string `json:"url"`
	} `json:"result"`
}

var _ ports.TelegraphPageCreator = (*Client)(nil)

// NewClient creates a Telegraph API client. A blank token is rejected so a
// misconfigured worker fails during construction rather than on every job.
func NewClient(accessToken string, httpClient *http.Client) (*Client, error) {
	return newClient(accessToken, defaultAPIURL, httpClient)
}

// NewClientWithEndpoint allows tests to exercise the API adapter against a local
// HTTP test server. Production code should use NewClient.
func NewClientWithEndpoint(accessToken, apiURL string, httpClient *http.Client) (*Client, error) {
	return newClient(accessToken, apiURL, httpClient)
}

func newClient(accessToken, apiURL string, httpClient *http.Client) (*Client, error) {
	accessToken = strings.TrimSpace(accessToken)
	if accessToken == "" {
		return nil, errors.New("Telegraph access token is required")
	}
	parsed, err := url.Parse(strings.TrimSpace(apiURL))
	if err != nil || parsed.Host == "" || parsed.User != nil ||
		(parsed.Scheme != "https" && parsed.Scheme != "http") ||
		parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, errors.New("Telegraph API URL must be an absolute HTTP(S) URL")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: requestTimeout}
	}
	return &Client{
		accessToken: accessToken,
		apiURL:      strings.TrimRight(parsed.String(), "/"),
		httpClient:  httpClient,
	}, nil
}

// CreatePage sends one serialized Telegraph page. The access token is included
// only in the POST form and is never added to error messages or logs.
func (c *Client) CreatePage(ctx context.Context, title string, content []byte) (string, error) {
	if c == nil || c.accessToken == "" || c.httpClient == nil {
		return "", errors.New("Telegraph client is not configured")
	}
	if ctx == nil {
		return "", errors.New("Telegraph request context is nil")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return "", errors.New("Telegraph page title is required")
	}
	if len(content) == 0 || len(content) > maxContentBytes || !json.Valid(content) {
		return "", errors.New("Telegraph page content is empty, oversized, or invalid JSON")
	}

	requestCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	form := url.Values{}
	form.Set("access_token", c.accessToken)
	form.Set("title", title)
	form.Set("content", string(content))
	request, err := http.NewRequestWithContext(
		requestCtx,
		http.MethodPost,
		c.apiURL+"/createPage",
		strings.NewReader(form.Encode()),
	)
	if err != nil {
		return "", fmt.Errorf("prepare Telegraph API request: %w", err)
	}
	request.Header.Set("Accept", "application/json")
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

	response, err := c.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("Telegraph API request failed")
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, maxResponseBytes+1))
	if err != nil {
		return "", errors.New("could not read Telegraph API response")
	}
	if len(body) > maxResponseBytes {
		return "", errors.New("Telegraph API response exceeded the allowed size")
	}
	var envelope createPageResponse
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", fmt.Errorf("Telegraph API returned invalid JSON (HTTP %d)", response.StatusCode)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices || !envelope.OK {
		return "", fmt.Errorf("Telegraph API rejected page creation (HTTP %d)", response.StatusCode)
	}
	if !domain.IsTelegraphPageURL(envelope.Result.URL) {
		return "", domain.ErrInvalidTelegraphLink
	}
	return envelope.Result.URL, nil
}
