package main

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/httpserver"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/telegrambot"
)

type telegramRuntime struct {
	primaryAPI          *telegrambot.HTTPClient
	botUsernameProvider httpserver.TelegramBotUsernameProvider
	workersDisabled     bool
}

func newTelegramRuntime(cfg config.Config) telegramRuntime {
	runtime := telegramRuntime{
		workersDisabled: strings.EqualFold(strings.TrimSpace(os.Getenv("APP_ENV")), "test") &&
			strings.EqualFold(strings.TrimSpace(os.Getenv("E2E_DISABLE_TELEGRAM_BOT")), "true"),
	}
	if cfg.TelegramBotToken != "" && !runtime.workersDisabled {
		runtime.primaryAPI = telegrambot.NewHTTPClient(cfg.TelegramBotToken)
		runtime.botUsernameProvider = newCachedTelegramBotUsernameProvider(runtime.primaryAPI)
	}
	return runtime
}

// cachedTelegramBotUsernameProvider resolves the bot username once and retries after failures.
type cachedTelegramBotUsernameProvider struct {
	api      *telegrambot.HTTPClient
	mu       sync.Mutex
	username string
}

func newCachedTelegramBotUsernameProvider(api *telegrambot.HTTPClient) *cachedTelegramBotUsernameProvider {
	return &cachedTelegramBotUsernameProvider{api: api}
}

func (p *cachedTelegramBotUsernameProvider) GetBotUsername(ctx context.Context) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if p.username != "" {
		return p.username, nil
	}
	if p.api == nil {
		return "", errors.New("Telegram Bot API is not configured")
	}

	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	me, err := p.api.GetMe(lookupCtx)
	if err != nil {
		return "", err
	}
	username := strings.TrimPrefix(strings.TrimSpace(me.Username), "@")
	if username == "" {
		return "", errors.New("Telegram Bot API returned an empty username")
	}
	p.username = username
	return username, nil
}
