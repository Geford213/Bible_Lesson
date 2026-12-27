package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/notifications_bot/internal/models"
)

const internalServiceTokenHeader = "X-Internal-Service-Token"

type UserServiceClient struct {
	baseURL    string
	token      string
	workerID   string
	httpClient *http.Client
}

func NewUserServiceClient(baseURL, token, workerID string, timeout time.Duration) (*UserServiceClient, error) {
	httpClient, normalizedURL, err := newInternalHTTPClient(baseURL, token, timeout)
	if err != nil {
		return nil, err
	}
	workerID = strings.TrimSpace(workerID)
	if workerID == "" {
		return nil, fmt.Errorf("User Service client requires a worker ID")
	}
	return &UserServiceClient{baseURL: normalizedURL, token: strings.TrimSpace(token), workerID: workerID, httpClient: httpClient}, nil
}

func newInternalHTTPClient(baseURL, token string, timeout time.Duration) (*http.Client, string, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	token = strings.TrimSpace(token)
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return nil, "", fmt.Errorf("invalid internal service base URL")
	}
	if token == "" {
		return nil, "", fmt.Errorf("internal service token is required")
	}
	if timeout <= 0 {
		timeout = 15 * time.Second
	}
	httpClient := &http.Client{Timeout: timeout}
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return httpClient, baseURL, nil
}

func (c *UserServiceClient) doJSON(ctx context.Context, method, path string, input, output any) (int, error) {
	if c == nil || c.httpClient == nil || c.token == "" {
		return 0, models.ErrServiceUnavailable
	}
	return doInternalJSON(ctx, c.httpClient, c.baseURL, c.token, method, path, input, output)
}

func doInternalJSON(ctx context.Context, httpClient *http.Client, baseURL, token, method, path string, input, output any) (int, error) {
	var body io.Reader
	if input != nil {
		encoded, err := json.Marshal(input)
		if err != nil {
			return 0, fmt.Errorf("encode internal service request: %w", err)
		}
		body = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, body)
	if err != nil {
		return 0, fmt.Errorf("create internal service request: %w", err)
	}
	req.Header.Set(internalServiceTokenHeader, token)
	req.Header.Set("Accept", "application/json")
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ctx.Err()
		}
		return 0, models.ErrServiceUnavailable
	}
	defer resp.Body.Close()
	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return resp.StatusCode, models.ErrServiceUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(responseBody, &apiErr)
		switch resp.StatusCode {
		case http.StatusNotFound:
			return resp.StatusCode, models.ErrNotFound
		case http.StatusConflict:
			return resp.StatusCode, models.ErrConflict
		case http.StatusBadRequest:
			if apiErr.Error == "invalid_state" {
				return resp.StatusCode, models.ErrInvalidState
			}
			return resp.StatusCode, models.ErrInvalidInput
		case http.StatusUnprocessableEntity:
			return resp.StatusCode, models.ErrInvalidState
		case http.StatusTooManyRequests:
			return resp.StatusCode, models.ErrRateLimited
		case http.StatusUnauthorized, http.StatusForbidden:
			return resp.StatusCode, models.ErrUnauthorized
		case http.StatusServiceUnavailable, http.StatusGatewayTimeout:
			return resp.StatusCode, models.ErrServiceUnavailable
		default:
			return resp.StatusCode, fmt.Errorf("internal service returned HTTP %d", resp.StatusCode)
		}
	}
	if output != nil && len(responseBody) > 0 {
		if err := json.Unmarshal(responseBody, output); err != nil {
			return resp.StatusCode, fmt.Errorf("decode internal service response: %w", err)
		}
	}
	return resp.StatusCode, nil
}

type staffLookupRequest struct {
	TelegramUserID int64 `json:"telegram_user_id"`
}

type staffBindRequest struct {
	TelegramUserID   int64  `json:"telegram_user_id"`
	TelegramUsername string `json:"telegram_username"`
	LinkToken        string `json:"link_token"`
}

func (c *UserServiceClient) FindByTelegramID(ctx context.Context, telegramID int64) (models.StaffTelegramAccount, error) {
	if telegramID <= 0 {
		return models.StaffTelegramAccount{}, models.ErrInvalidInput
	}
	var account models.StaffTelegramAccount
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/staff/telegram/accounts/lookup",
		staffLookupRequest{TelegramUserID: telegramID}, &account)
	return account, err
}

func (c *UserServiceClient) BindTelegramAccount(ctx context.Context, telegramID int64, username, token string) (models.StaffTelegramAccount, error) {
	if telegramID <= 0 || strings.TrimSpace(token) == "" {
		return models.StaffTelegramAccount{}, models.ErrInvalidInput
	}
	var account models.StaffTelegramAccount
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/staff/telegram/accounts/bind",
		staffBindRequest{TelegramUserID: telegramID, TelegramUsername: username, LinkToken: token}, &account)
	return account, err
}

func (c *UserServiceClient) RestoreNotifications(ctx context.Context, staffID int64) error {
	if staffID <= 0 {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/staff/notifications/restore",
		struct {
			StaffID int64 `json:"staff_id"`
		}{StaffID: staffID}, nil)
	return err
}

func (c *UserServiceClient) GetUnreadMessageReminderInterval(ctx context.Context, staffID int64) (int, error) {
	if staffID <= 0 {
		return 0, models.ErrInvalidInput
	}
	var result struct {
		IntervalMinutes int `json:"interval_minutes"`
	}
	path := "/internal/v1/staff/notifications/" + strconv.FormatInt(staffID, 10) + "/unread-reminder-interval"
	_, err := c.doJSON(ctx, http.MethodGet, path, nil, &result)
	return result.IntervalMinutes, err
}

func (c *UserServiceClient) SetUnreadMessageReminderInterval(ctx context.Context, staffID int64, minutes int) error {
	if staffID <= 0 {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPut,
		"/internal/v1/staff/notifications/"+strconv.FormatInt(staffID, 10)+"/unread-reminder-interval",
		struct {
			IntervalMinutes int `json:"interval_minutes"`
		}{IntervalMinutes: minutes}, nil)
	return err
}

func (c *UserServiceClient) ClaimUpdate(ctx context.Context, updateID int64) (string, bool, bool, error) {
	if updateID <= 0 {
		return "", false, false, models.ErrInvalidInput
	}
	var result struct {
		ClaimToken string `json:"claim_token"`
		Claimed    bool   `json:"claimed"`
		Processed  bool   `json:"processed"`
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/telegram/updates/claim", struct {
		BotID        string `json:"bot_id"`
		UpdateID     int64  `json:"update_id"`
		WorkerID     string `json:"worker_id"`
		LeaseSeconds int    `json:"lease_seconds"`
	}{BotID: "notifications", UpdateID: updateID, WorkerID: c.workerID, LeaseSeconds: 90}, &result)
	return result.ClaimToken, result.Claimed, result.Processed, err
}

func (c *UserServiceClient) MarkUpdateProcessed(ctx context.Context, updateID int64, token string) error {
	if updateID <= 0 || token == "" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/telegram/updates/"+strconv.FormatInt(updateID, 10)+"/complete",
		struct {
			ClaimToken string `json:"claim_token"`
		}{ClaimToken: token}, nil)
	return err
}

func (c *UserServiceClient) ReleaseUpdateClaim(ctx context.Context, updateID int64, token string) error {
	if updateID <= 0 || token == "" {
		return models.ErrInvalidInput
	}
	_, err := c.doJSON(ctx, http.MethodPost, "/internal/v1/telegram/updates/"+strconv.FormatInt(updateID, 10)+"/release",
		struct {
			ClaimToken string `json:"claim_token"`
		}{ClaimToken: token}, nil)
	return err
}


// CheckReady verifies that the User Service has wired its required dependencies.
func (c *UserServiceClient) CheckReady(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodGet, "/health/ready", nil, nil)
	return err
}
