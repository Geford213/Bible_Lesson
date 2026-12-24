package main

import (
	"context"

	scriptureapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/api"
	scripturedomain "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
)

type scriptureChapterService interface {
	GetChapter(context.Context, scripturedomain.ChapterReference) (scripturedomain.Chapter, error)
}

type scriptureTelegraphService interface {
	PublishChapter(context.Context, scripturedomain.ChapterReference) (string, error)
	CachedChapterURL(context.Context, scripturedomain.ChapterReference) (string, error)
}

type scriptureChapterProviderAdapter struct {
	service scriptureChapterService
}

func newScriptureChapterProviderAdapter(service scriptureChapterService) scriptureapi.ChapterProvider {
	if service == nil {
		return nil
	}
	return &scriptureChapterProviderAdapter{service: service}
}

func (a *scriptureChapterProviderAdapter) GetChapter(
	ctx context.Context,
	reference scriptureapi.ChapterReference,
) (scriptureapi.Chapter, error) {
	if a == nil || a.service == nil {
		return scriptureapi.Chapter{}, scriptureapi.ErrNotConfigured
	}
	domainReference, err := scriptureDomainReference(reference)
	if err != nil {
		return scriptureapi.Chapter{}, err
	}
	chapter, err := a.service.GetChapter(ctx, domainReference)
	if err != nil {
		return scriptureapi.Chapter{}, err
	}
	return scriptureChapterDTO(chapter), nil
}

type scriptureTelegraphProviderAdapter struct {
	service scriptureTelegraphService
}

func newScriptureTelegraphProviderAdapter(service scriptureTelegraphService) scriptureapi.TelegraphProvider {
	if service == nil {
		return nil
	}
	return &scriptureTelegraphProviderAdapter{service: service}
}

func (a *scriptureTelegraphProviderAdapter) PublishChapter(
	ctx context.Context,
	reference scriptureapi.ChapterReference,
) (string, error) {
	if a == nil || a.service == nil {
		return "", scriptureapi.ErrNotConfigured
	}
	domainReference, err := scriptureDomainReference(reference)
	if err != nil {
		return "", err
	}
	return a.service.PublishChapter(ctx, domainReference)
}

func (a *scriptureTelegraphProviderAdapter) CachedChapterURL(
	ctx context.Context,
	reference scriptureapi.ChapterReference,
) (string, error) {
	if a == nil || a.service == nil {
		return "", scriptureapi.ErrNotConfigured
	}
	domainReference, err := scriptureDomainReference(reference)
	if err != nil {
		return "", err
	}
	return a.service.CachedChapterURL(ctx, domainReference)
}

func scriptureDomainReference(reference scriptureapi.ChapterReference) (scripturedomain.ChapterReference, error) {
	result, err := scripturedomain.NewChapterReference(
		reference.BookID,
		reference.ChapterNumber,
		reference.TranslationCode,
	)
	if err != nil {
		return scripturedomain.ChapterReference{}, scriptureapi.ErrInvalidReference
	}
	return result, nil
}

func scriptureChapterDTO(chapter scripturedomain.Chapter) scriptureapi.Chapter {
	result := scriptureapi.Chapter{
		Reference: scriptureapi.ChapterReference{
			TranslationCode: chapter.Reference.TranslationCode.String(),
			BookID:          int(chapter.Reference.BookID),
			ChapterNumber:   chapter.Reference.ChapterNumber,
		},
		BookName: chapter.BookName,
		Verses:   make([]scriptureapi.Verse, len(chapter.Verses)),
		Source: scriptureapi.SourceMetadata{
			Provider: chapter.Source.Provider,
			Version:  chapter.Source.Version,
		},
		ContentChecksum: string(chapter.ContentChecksum),
		FetchedAt:       chapter.FetchedAt,
		CreatedAt:       chapter.CreatedAt,
		UpdatedAt:       chapter.UpdatedAt,
	}
	if chapter.Source.Copyright != nil {
		copyright := *chapter.Source.Copyright
		result.Source.Copyright = &copyright
	}
	for index, verse := range chapter.Verses {
		result.Verses[index] = scriptureapi.Verse{Number: verse.Number, Text: verse.Text}
	}
	return result
}

var (
	_ scriptureapi.ChapterProvider   = (*scriptureChapterProviderAdapter)(nil)
	_ scriptureapi.TelegraphProvider = (*scriptureTelegraphProviderAdapter)(nil)
)
