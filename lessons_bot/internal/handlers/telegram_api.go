package telegrambot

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
	apiBaseURL               = "https://api.telegram.org"
	longPollTimeout          = 30
	httpRequestLimit         = 4 << 20
	callbackAckCacheCapacity = 4096
)

type TelegramAPI interface {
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
	if e.Description == "" {
		return fmt.Sprintf("Telegram Bot API вернул ошибку %d", e.Code)
	}
	return fmt.Sprintf("Telegram Bot API, ошибка %d: %s", e.Code, e.Description)
}

type TelegramErrorKind string

const (
	TelegramErrorAPIFailure         TelegramErrorKind = "telegram_api_error"
	TelegramErrorMessageUnchanged   TelegramErrorKind = "message_not_modified"
	TelegramErrorMessageNotFound    TelegramErrorKind = "message_not_found"
	TelegramErrorMessageNotEditable TelegramErrorKind = "message_not_editable"
	TelegramErrorRateLimited        TelegramErrorKind = "rate_limited"
	TelegramErrorServerFailure      TelegramErrorKind = "telegram_server_error"
	TelegramErrorTimeout            TelegramErrorKind = "request_timeout"
	TelegramErrorCancelled          TelegramErrorKind = "request_cancelled"
	TelegramErrorNetwork            TelegramErrorKind = "network_error"
)

// classifyTelegramAPIError provides a stable category for logs and fallback decisions.
// It never includes the bot token or the raw request URL.
func classifyTelegramAPIError(err error) TelegramErrorKind {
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
			return TelegramErrorMessageUnchanged
		case status == http.StatusBadRequest &&
			(strings.Contains(description, "message to edit not found") ||
				strings.Contains(description, "message not found")):
			return TelegramErrorMessageNotFound
		case status == http.StatusBadRequest &&
			(strings.Contains(description, "message can't be edited") ||
				strings.Contains(description, "message can not be edited")):
			return TelegramErrorMessageNotEditable
		case status == http.StatusTooManyRequests:
			return TelegramErrorRateLimited
		case status >= http.StatusInternalServerError:
			return TelegramErrorServerFailure
		default:
			return TelegramErrorAPIFailure
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return TelegramErrorTimeout
	}
	if errors.Is(err, context.Canceled) {
		return TelegramErrorCancelled
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return TelegramErrorTimeout
	}
	return TelegramErrorNetwork
}

// isMessageEditUnavailable is true only for an explicit Telegram rejection proving
// that the target message cannot be edited. Transport and server errors are ambiguous.
func isMessageEditUnavailable(err error) bool {
	kind := classifyTelegramAPIError(err)
	return kind == TelegramErrorMessageNotFound || kind == TelegramErrorMessageNotEditable
}

type HTTPClient struct {
	token      string
	baseURL    string
	httpClient *http.Client
}

func NewHTTPClient(token string) *HTTPClient {
	// Every Bot API call receives its own context deadline in call(). A zero
	// client timeout preserves the long-polling window and HTTP keep-alive reuse.
	return newHTTPClient(strings.TrimSpace(token), apiBaseURL, &http.Client{})
}

func newHTTPClient(token, baseURL string, client *http.Client) *HTTPClient {
	if client == nil {
		client = &http.Client{}
	}
	safeClient := *client
	// Telegram Bot API calls put the bot token in the URL path. Never follow a
	// redirect, which could forward that credential to another host.
	safeClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &HTTPClient{token: token, baseURL: strings.TrimRight(baseURL, "/"), httpClient: &safeClient}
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
	payload := map[string]any{
		"offset":          offset,
		"timeout":         timeout,
		"allowed_updates": []string{"message", "callback_query"},
	}
	err := c.call(ctx, "getUpdates", payload, &updates)
	return updates, err
}

func (c *HTTPClient) SendMessage(ctx context.Context, chatID int64, text string) error {
	return c.call(ctx, "sendMessage", map[string]any{
		"chat_id": chatID,
		"text":    text,
	}, nil)
}

// htmlTelegramAPI is implemented by clients that can render formatted Telegram messages.
type htmlTelegramAPI interface {
	SendHTMLMessageWithKeyboard(context.Context, int64, string, *InlineKeyboardMarkup) (int64, error)
	EditHTMLMessageText(context.Context, int64, int64, string, *InlineKeyboardMarkup) error
}

func (c *HTTPClient) SendMessageWithKeyboard(ctx context.Context, chatID int64, text string, replyMarkup *InlineKeyboardMarkup) (int64, error) {
	return c.sendMessageWithKeyboard(ctx, chatID, text, replyMarkup, "")
}

func (c *HTTPClient) SendHTMLMessageWithKeyboard(ctx context.Context, chatID int64, text string, replyMarkup *InlineKeyboardMarkup) (int64, error) {
	return c.sendMessageWithKeyboard(ctx, chatID, text, replyMarkup, "HTML")
}

func (c *HTTPClient) sendMessageWithKeyboard(ctx context.Context, chatID int64, text string, replyMarkup *InlineKeyboardMarkup, parseMode string) (int64, error) {
	payload := map[string]any{"chat_id": chatID, "text": text}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
		if parseMode == "HTML" {
			payload["link_preview_options"] = map[string]bool{"is_disabled": true}
		}
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	var sent struct {
		MessageID int64 `json:"message_id"`
	}
	if err := c.call(ctx, "sendMessage", payload, &sent); err != nil {
		return 0, err
	}
	return sent.MessageID, nil
}

func (c *HTTPClient) EditMessageText(ctx context.Context, chatID, messageID int64, text string, replyMarkup *InlineKeyboardMarkup) error {
	return c.editMessageText(ctx, chatID, messageID, text, replyMarkup, "")
}

func (c *HTTPClient) EditHTMLMessageText(ctx context.Context, chatID, messageID int64, text string, replyMarkup *InlineKeyboardMarkup) error {
	return c.editMessageText(ctx, chatID, messageID, text, replyMarkup, "HTML")
}

func (c *HTTPClient) editMessageText(ctx context.Context, chatID, messageID int64, text string, replyMarkup *InlineKeyboardMarkup, parseMode string) error {
	payload := map[string]any{"chat_id": chatID, "message_id": messageID, "text": text}
	if parseMode != "" {
		payload["parse_mode"] = parseMode
		if parseMode == "HTML" {
			payload["link_preview_options"] = map[string]bool{"is_disabled": true}
		}
	}
	if replyMarkup != nil {
		payload["reply_markup"] = replyMarkup
	}
	return c.call(ctx, "editMessageText", payload, nil)
}

func (c *HTTPClient) DeleteMessage(ctx context.Context, chatID, messageID int64) error {
	return c.call(ctx, "deleteMessage", map[string]any{"chat_id": chatID, "message_id": messageID}, nil)
}

func (c *HTTPClient) AnswerCallbackQuery(ctx context.Context, callbackQueryID, text string) error {
	payload := map[string]any{"callback_query_id": callbackQueryID}
	if text != "" {
		payload["text"] = text
	}
	return c.call(ctx, "answerCallbackQuery", payload, nil)
}

const (
	telegramCallbackTimeout = 3 * time.Second
	telegramRequestTimeout  = 10 * time.Second
	telegramLongPollMargin  = 5 * time.Second
)

func telegramMethodTimeout(method string, payload any) time.Duration {
	switch method {
	case "answerCallbackQuery":
		return telegramCallbackTimeout
	case "getUpdates":
		if values, ok := payload.(map[string]any); ok {
			if seconds, ok := values["timeout"].(int); ok && seconds > 0 {
				return time.Duration(seconds)*time.Second + telegramLongPollMargin
			}
		}
		return telegramRequestTimeout
	default:
		return telegramRequestTimeout
	}
}

func (c *HTTPClient) call(ctx context.Context, method string, payload any, result any) error {
	requestCtx, cancel := context.WithTimeout(ctx, telegramMethodTimeout(method, payload))
	defer cancel()

	body, err := json.Marshal(payload)
	if err != nil {
		return errors.New("не удалось подготовить запрос к Telegram Bot API")
	}

	endpoint := c.baseURL + "/bot" + c.token + "/" + method
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return errors.New("не удалось создать запрос к Telegram Bot API")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		// Ошибка net/http может включать URL с токеном, поэтому исходная ошибка не возвращается.
		return errors.New("сетевой запрос к Telegram Bot API завершился ошибкой")
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, httpRequestLimit))
	if err != nil {
		if requestCtx.Err() != nil {
			return requestCtx.Err()
		}
		return errors.New("не удалось прочитать ответ Telegram Bot API")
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
		return fmt.Errorf("Telegram Bot API вернул некорректный ответ (HTTP %d)", resp.StatusCode)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices || !envelope.OK {
		code := envelope.ErrorCode
		if code == 0 {
			code = resp.StatusCode
		}
		return &APIError{
			Code: code, HTTPStatus: resp.StatusCode, Description: envelope.Description,
			RetryAfter: time.Duration(envelope.Parameters.RetryAfter) * time.Second,
		}
	}
	if result != nil {
		if err := json.Unmarshal(envelope.Result, result); err != nil {
			return errors.New("не удалось разобрать результат Telegram Bot API")
		}
	}
	return nil
}
