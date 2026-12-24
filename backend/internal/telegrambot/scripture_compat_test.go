package telegrambot

import (
	"context"
	"testing"

	scriptureapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/api"
)

type compatChapterQuery struct{}

func (compatChapterQuery) GetChapter(_ context.Context, reference scriptureapi.ChapterReference) (scriptureapi.Chapter, error) {
	return scriptureapi.Chapter{
		Reference: reference,
		BookName:  "Псалтирь",
		Verses:    []scriptureapi.Verse{{Number: 1, Text: "Блажен муж."}},
	}, nil
}

type compatTelegraphUseCase struct {
	publishedReference scriptureapi.ChapterReference
	cachedReference    scriptureapi.ChapterReference
}

func (f *compatTelegraphUseCase) PublishChapter(_ context.Context, reference scriptureapi.ChapterReference) (string, error) {
	f.publishedReference = reference
	return "https://telegra.ph/published", nil
}

func (f *compatTelegraphUseCase) CachedChapterURL(_ context.Context, reference scriptureapi.ChapterReference) (string, error) {
	f.cachedReference = reference
	return "https://telegra.ph/cached", nil
}

type compatTelegraphWorker struct {
	called bool
}

func (f *compatTelegraphWorker) Run(context.Context) error {
	f.called = true
	return nil
}

func TestScripturePublicAPIAdaptersKeepTelegramContracts(t *testing.T) {
	publisherUseCase := &compatTelegraphUseCase{}
	workerUseCase := &compatTelegraphWorker{}
	module := scriptureapi.NewScripture(compatChapterQuery{}, publisherUseCase, workerUseCase)

	publisher := NewScriptureChapterPublisher(module)
	if publisher == nil {
		t.Fatal("expected Telegram chapter publisher adapter")
	}
	reference := ChapterReference{BookID: 19, Chapter: 3, Translation: "synodal"}
	url, err := publisher.PublishChapter(context.Background(), reference)
	if err != nil {
		t.Fatal(err)
	}
	if url != "https://telegra.ph/published" ||
		publisherUseCase.publishedReference.BookID != 19 ||
		publisherUseCase.publishedReference.ChapterNumber != 3 {
		t.Fatalf("unexpected publication bridge result: %q %+v", url, publisherUseCase.publishedReference)
	}

	cachedReader, ok := publisher.(cachedChapterLinkReader)
	if !ok {
		t.Fatal("Telegram adapter must retain cached URL lookup")
	}
	cachedURL, err := cachedReader.CachedChapterURL(context.Background(), reference)
	if err != nil {
		t.Fatal(err)
	}
	if cachedURL != "https://telegra.ph/cached" ||
		publisherUseCase.cachedReference.ChapterNumber != 3 {
		t.Fatalf("unexpected cache bridge result: %q %+v", cachedURL, publisherUseCase.cachedReference)
	}

	worker := NewScriptureTelegraphWorker(module)
	if worker == nil {
		t.Fatal("expected Telegram worker lifecycle adapter")
	}
	if err := worker.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !workerUseCase.called {
		t.Fatal("module worker was not started")
	}
}
