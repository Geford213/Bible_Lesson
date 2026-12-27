package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

const (
	apiBaseURL       = "https://api.telegram.org"
	longPollTimeout  = 30
	requestBodyLimit = 4 << 20
)

type API interface {
	GetMe(context.Context) (User, error)
	DeleteWebhook(context.Context) error
	GetUpdates(context.Context, int64, int) ([]Update, error)
	SendMessage(context.Context, int64, string) error
	SendMessageWithKeyboard(context.Context, int64, string, *InlineKeyboardMarkup) (int64, error)
	EditMessageText(context.Context, int64, int64, string, *InlineKeyboardMarkup) error
	AnswerCallbackQuery(context.Context, string, string) error
}

type APIError struct {
	Code        int
	HTTPStatus  int
	Description string
	RetryAfter  time.Duration
}

func (e *APIError) Error() string {
	if e == nil {
		return "Telegram Bot API error"
	}
	if e.Description == "" {
		return fmt.Sprintf("Telegram Bot API error %d", e.Code)
	}
	return fmt.Sprintf("Telegram Bot API error %d: %s", e.Code, e.Description)
}

type ErrorKind string

const (
	ErrorAPIFailure         ErrorKind = "telegram_api_error"
	ErrorMessageUnchanged   ErrorKind = "message_not_modified"
	ErrorMessageNotFound    ErrorKind = "message_not_found"
	ErrorMessageNotEditable ErrorKind = "message_not_editable"
	ErrorRateLimited        ErrorKind = "rate_limited"
	ErrorServerFailure      ErrorKind = "telegram_server_error"
	ErrorTimeout            ErrorKind = "request_timeout"
	ErrorCancelled          ErrorKind = "request_cancelled"
	ErrorNetwork            ErrorKind = "network_error"
)

type HTTPClient struct {
	token      string
	baseURL    string
	httpClient *http.Client
}

func NewHTTPClient(token string) *HTTPClient {
	client := &http.Client{}
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HTTPClient{
		token: strings.TrimSpace(token), baseURL: apiBaseURL, httpClient: client,
	}
}

func (c *HTTPClient) GetMe(ctx context.Context) (User, error) {
	var user User
	err := c.call(ctx, "getMe", map[string]any{}, &user)
	return user, err
}

func (c *HTTPClient) DeleteWebhook(ctx context.Context) error {
	return c.call(ctx, "deleteWebhook", map[string]any{"drop_pending_updates": false}, nil)
}

func (c *HTTPClient) GetUpdates(ctx context.Context, offset int64, timeout int) ([]Update, error) {
	var updates []Update
	err := c.call(ctx, "getUpdates", map[string]any{
		"offset": offset, "timeout": timeout,
		"allowed_updates": []string{"message", "callback_query"},
	}, &updates)
	return updates, err
}

func (c *HTTPClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	return c.call(ctx, "sendMessage", map[string]any{"chat_id": chatID, "text": text}, nil)
}

func (c *HTTPClient) SendMessageWithKeyboard(ctx context.Context, chatID int64, text string, markup *InlineKeyboardMarkup) (int64, error) {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	var result struct {
		MessageID int64 `json:"message_id"`
	}
	if err := c.call(ctx, "sendMessage", payload, &result); err != nil {
		return 0, err
	}
	return result.MessageID, nil
}

func (c *HTTPClient) EditMessageText(ctx context.Context, chatID, messageID int64, text string, markup *InlineKeyboardMarkup) error {
	payload := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}
	if markup != nil {
		payload["reply_markup"] = markup
	}
	return c.call(ctx, "editMessageText", payload, nil)
}

func (c *HTTPClient) AnswerCallbackQuery(ctx context.Context, callbackID, text string) error {
	payload := map[string]any{"callback_query_id": callbackID}
	if text != "" {
		payload["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", payload, nil)
}

func (c *HTTPClient) call(ctx context.Context, method string, payload any, result any) error {
	if c == nil || c.token == "" || c.httpClient == nil {
		return errors.New("Telegram API client is not configured")
	}
	timeout := 10 * time.Second
	switch method {
	case "getUpdates":
		timeout = time.Duration(longPollTimeout+5) * time.Second
	case "answerCallbackQuery":
		timeout = 3 * time.Second
	}
	requestCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("could not encode Telegram API request")
	}
	endpoint := c.baseURL + "/bot" + c.token + "/" + method
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("could not create Telegram API request")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		return errors.New("network request to Telegram Bot API failed")
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, requestBodyLimit))
	if err != nil {
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		return errors.New("could not read Telegram Bot API response")
	}
	var envelope struct {
		OK          bool            `json:"ok"`
		Result      json.RawMessage `json:"result"`
		ErrorCode   int             `json:"error_code"`
		Description string          `json:"description"`
		Parameters  struct {
			RetryAfter int `json:"retry_after"`
		} `json:"parameters"`
	}
	if err := json.Unmarshal(responseBody, &envelope); err != nil {
		return fmt.Errorf("Telegram Bot API returned invalid response (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 || !envelope.OK {
		code := envelope.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{
			Code: code, HTTPStatus: resp.StatusCode, Description: envelope.Description,
			RetryAfter: time.Duration(envelope.Parameters.RetryAfter) * time.Second,
		}
	}
	if result != nil && len(envelope.Result) > 0 {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return errors.New("could not decode Telegram Bot API result")
		}
	}
	return nil
}

func ClassifyError(err error) ErrorKind {
	if err == nil {
		return ""
	}
	var apiErr *APIError
	if errors.As(err, &apiErr) {
		description := strings.ToLower(apiErr.Description)
		status := apiErr.HTTPStatus
		if status == 0 {
			status = apiErr.Code
		}
		switch {
		case status == http.StatusBadRequest && strings.Contains(description, "message is not modified"):
			return ErrorMessageUnchanged
		case status == http.StatusBadRequest &&
			(strings.Contains(description, "message to edit not found") || strings.Contains(description, "message not found")):
			return ErrorMessageNotFound
		case status == http.StatusBadRequest &&
			(strings.Contains(description, "message can't be edited") ||
				strings.Contains(description, "message can not be edited")):
			return ErrorMessageNotEditable
		case status == http.StatusTooManyRequests || apiErr.Code == http.StatusTooManyRequests:
			return ErrorRateLimited
		case status >= http.StatusInternalServerError || apiErr.Code >= http.StatusInternalServerError:
			return ErrorServerFailure
		default:
			return ErrorAPIFailure
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrorTimeout
	}
	if errors.Is(err, context.Canceled) {
		return ErrorCancelled
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return ErrorTimeout
	}
	return ErrorNetwork
}

func IsFatalError(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	return apiErr.Code == http.StatusUnauthorized || apiErr.Code == http.StatusForbidden || apiErr.Code == http.StatusConflict
}

func RetryDelay(err error, backoff time.Duration) time.Duration {
	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr != nil &&
		(apiErr.Code == http.StatusTooManyRequests || apiErr.HTTPStatus == http.StatusTooManyRequests) &&
		apiErr.RetryAfter > backoff {
		return apiErr.RetryAfter
	}
	return backoff
}
