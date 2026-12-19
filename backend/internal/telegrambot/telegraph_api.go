package telegrambot

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

func (p *TelegraphPublisher) createPage(ctx context.Context, title string, content []telegraphNode) (string, error) {
	encodedContent, err := json.Marshal(content)
	if err != nil {
		return "", fmt.Errorf("подготовить запрос Telegraph: %w", err)
	}
	if len(encodedContent) > telegraphContentMax {
		return "", fmt.Errorf("содержимое статьи Telegraph превышает лимит в 64 КБ")
	}

	form := url.Values{}
	form.Set("access_token", p.accessToken)
	form.Set("title", title)
	form.Set("content", string(encodedContent))

	request, err := http.NewRequestWithContext(ctx, http.MethodPost, p.apiURL+"/createPage", strings.NewReader(form.Encode()))
	if err != nil {
		return "", errors.New("не удалось создать запрос к Telegraph API")
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=UTF-8")

	response, err := p.httpClient.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", errors.New("сетевой запрос к Telegraph API завершился ошибкой")
	}
	defer response.Body.Close()

	body, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", errors.New("не удалось прочитать ответ Telegraph API")
	}
	var envelope struct {
		OK     bool   `json:"ok"`
		Error  string `json:"error"`
		Result struct {
			URL string `json:"url"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return "", fmt.Errorf("Telegraph API вернул некорректный ответ (HTTP %d)", response.StatusCode)
	}
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices || !envelope.OK {
		if envelope.Error != "" {
			return "", fmt.Errorf("Telegraph API отклонил публикацию: %s", envelope.Error)
		}
		return "", fmt.Errorf("Telegraph API отклонил публикацию (HTTP %d)", response.StatusCode)
	}
	if !isTelegraphPageURL(envelope.Result.URL) {
		return "", errors.New("Telegraph API вернул некорректную ссылку на статью")
	}
	return envelope.Result.URL, nil
}
