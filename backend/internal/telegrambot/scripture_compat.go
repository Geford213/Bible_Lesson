package telegrambot

import (
	"context"
	"errors"

	legacydomain "github.com/Quantum103/Telegramm-Bot/backend/internal/domain"

	scriptureapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/api"
)

type publicScripturePublisher interface {
	scriptureapi.ChapterPagePublisher
	scriptureapi.CachedChapterLinkReader
}

// scriptureChapterPublisherAdapter preserves the Telegram bot's existing
// ChapterPagePublisher contract while delegating to the Scripture public API.
type scriptureChapterPublisherAdapter struct {
	module publicScripturePublisher
}

var (
	_ ChapterPagePublisher    = (*scriptureChapterPublisherAdapter)(nil)
	_ cachedChapterLinkReader = (*scriptureChapterPublisherAdapter)(nil)
	_ TelegraphWorkerRunner   = (*scriptureWorkerRunnerAdapter)(nil)
)

// NewScriptureChapterPublisher adapts the module API to the existing Telegram
// constructor contract. It returns nil when the Scripture capability is disabled.
func NewScriptureChapterPublisher(module publicScripturePublisher) ChapterPagePublisher {
	if module == nil {
		return nil
	}
	return &scriptureChapterPublisherAdapter{module: module}
}

func (a *scriptureChapterPublisherAdapter) PublishChapter(ctx context.Context, reference ChapterReference) (string, error) {
	return a.module.PublishChapterPage(ctx, scriptureapi.ChapterReference{
		TranslationCode: reference.Translation,
		BookID:          reference.BookID,
		ChapterNumber:   reference.Chapter,
	})
}

func (a *scriptureChapterPublisherAdapter) CachedChapterURL(ctx context.Context, reference ChapterReference) (string, error) {
	pageURL, err := a.module.ReadCachedChapterURL(ctx, scriptureapi.ChapterReference{
		TranslationCode: reference.Translation,
		BookID:          reference.BookID,
		ChapterNumber:   reference.Chapter,
	})
	if errors.Is(err, scriptureapi.ErrChapterNotFound) || errors.Is(err, scriptureapi.ErrTelegraphLinkNotFound) {
		return "", legacydomain.ErrNotFound
	}
	return pageURL, err
}

// TelegraphWorkerRunner is the lifecycle shape consumed by the Telegram worker
// startup code. A module API worker can be adapted without exposing its queue.
type TelegraphWorkerRunner interface {
	Run(context.Context) error
}

type scriptureWorkerRunnerAdapter struct {
	module scriptureapi.TelegraphWorker
}

// NewScriptureTelegraphWorker bridges the module worker to the existing Run
// lifecycle contract used by cmd/api.
func NewScriptureTelegraphWorker(module scriptureapi.TelegraphWorker) TelegraphWorkerRunner {
	if module == nil {
		return nil
	}
	return &scriptureWorkerRunnerAdapter{module: module}
}

func (a *scriptureWorkerRunnerAdapter) Run(ctx context.Context) error {
	return a.module.RunTelegraphWorker(ctx)
}
