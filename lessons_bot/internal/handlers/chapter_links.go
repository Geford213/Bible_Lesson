package telegrambot

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

// ChapterLinkReader reads only links already prepared by Lessons Service.
// Publishing and durable chapter preparation remain owned by Lessons Service.
type ChapterLinkReader interface {
	CachedChapterURL(context.Context, models.ChapterReference) (string, error)
}

func (b *Bot) chapterTelegraphLinks(ctx context.Context, passages []models.BiblePassage) ([]string, string) {
	if len(passages) == 0 { return nil, "" }
	if b.chapterPublisher == nil { return nil, "Ссылка на полную главу пока не настроена." }
	targets := bibleChapterTargets(passages)
	if len(targets) == 0 { return nil, "Полная глава для указанного перевода пока не подключена." }

	links := make([]string, 0, len(targets))
	pending := false
	unavailable := false
	for _, target := range targets {
		pageURL, err := b.chapterPublisher.CachedChapterURL(ctx, models.ChapterReference{
			BookID: target.bookID, BookName: target.bookName,
			Chapter: target.chapter, Translation: "synodal",
		})
		if err != nil {
			if errors.Is(err, models.ErrNotFound) { pending = true } else {
				unavailable = true
				b.logger.Warn("failed to read prepared Bible chapter link from Lessons Service",
					"book", target.bookName, "chapter", target.chapter, "error", err)
			}
			continue
		}
		if !isTelegraphPageURL(pageURL) {
			unavailable = true
			b.logger.Warn("Lessons Service returned an invalid Telegraph URL", "book", target.bookName, "chapter", target.chapter)
			continue
		}
		label := "📖 Прочитать всю главу"
		if len(targets) > 1 { label = fmt.Sprintf("📖 %s %d", target.bookName, target.chapter) }
		links = append(links, fmt.Sprintf("<a href=%q>%s</a>", pageURL, label))
	}

	switch {
	case len(links) > 0 && (pending || unavailable):
		return links, "Некоторые ссылки на полные главы ещё готовятся или временно недоступны."
	case len(links) > 0:
		return links, ""
	case pending:
		return nil, "Ссылка на полную главу готовится. Откройте вопрос позже."
	case unavailable:
		return nil, "Не удалось загрузить ссылку на полную главу. Попробуйте позже."
	default:
		return nil, "Полная глава для указанного перевода пока не подключена."
	}
}

func isTelegraphPageURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || strings.Trim(parsed.Path, "/") == "" { return false }
	host := strings.ToLower(parsed.Hostname())
	return host == "telegra.ph" || host == "graph.org"
}
