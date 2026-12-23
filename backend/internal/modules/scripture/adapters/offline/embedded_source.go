package offline

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strconv"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

//go:embed chapters
var embeddedChapters embed.FS

type EmbeddedSource struct {
	files fs.FS
}

type chapterFile struct {
	Book        string       `json:"book"`
	Chapter     int          `json:"chapter"`
	Translation string       `json:"translation"`
	Verses      []verseFile  `json:"verses"`
}

type verseFile struct {
	Number int    `json:"number"`
	Text   string `json:"text"`
}

var _ ports.OfflineChapterSource = (*EmbeddedSource)(nil)

// NewEmbeddedSource reads optional chapter files embedded in this package.
func NewEmbeddedSource() *EmbeddedSource {
	return &EmbeddedSource{files: embeddedChapters}
}

// NewEmbeddedSourceWithFS allows tests or packaging tools to supply another read-only filesystem.
func NewEmbeddedSourceWithFS(files fs.FS) *EmbeddedSource {
	return &EmbeddedSource{files: files}
}

// LoadChapter reads an optional offline Synodal chapter. Offline chapters deliberately
// carry no external provider metadata and should not be persisted as fetched source data.
func (s *EmbeddedSource) LoadChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	if s == nil || s.files == nil {
		return domain.Chapter{}, fmt.Errorf("%w: offline filesystem is not configured", domain.ErrChapterNotFound)
	}
	if err := reference.Validate(); err != nil {
		return domain.Chapter{}, err
	}
	if err := ctx.Err(); err != nil {
		return domain.Chapter{}, err
	}

	filename := path.Join(
		"chapters",
		string(domain.SynodalTranslationCode),
		strconv.Itoa(int(reference.BookID)),
		strconv.Itoa(reference.ChapterNumber)+".json",
	)
	data, err := fs.ReadFile(s.files, filename)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return domain.Chapter{}, fmt.Errorf("%w: %s", domain.ErrChapterNotFound, filename)
		}
		return domain.Chapter{}, fmt.Errorf("offline: read embedded chapter: %w", err)
	}

	var stored chapterFile
	if err := json.Unmarshal(data, &stored); err != nil {
		return domain.Chapter{}, fmt.Errorf("%w: offline JSON: %v", domain.ErrInvalidChapter, err)
	}
	stored.Book = strings.TrimSpace(stored.Book)
	translation, err := domain.ParseTranslationCode(stored.Translation)
	if err != nil || translation != domain.SynodalTranslationCode {
		return domain.Chapter{}, fmt.Errorf("%w: offline file must contain the Synodal translation", domain.ErrInvalidChapter)
	}
	if stored.Book == "" || stored.Chapter != reference.ChapterNumber ||
		len(stored.Verses) == 0 || len(stored.Verses) > domain.MaxVersesPerChapter {
		return domain.Chapter{}, fmt.Errorf("%w: offline book name, chapter number, or verse count is invalid", domain.ErrInvalidChapter)
	}

	verses := make([]domain.Verse, len(stored.Verses))
	for index, item := range stored.Verses {
		if item.Number != index+1 {
			return domain.Chapter{}, fmt.Errorf("%w: offline verse numbers must be sequential", domain.ErrInvalidChapter)
		}
		verse, err := domain.NewVerse(item.Number, item.Text)
		if err != nil {
			return domain.Chapter{}, fmt.Errorf("%w: offline verse %d: %v", domain.ErrInvalidChapter, index+1, err)
		}
		verses[index] = verse
	}
	chapter, err := domain.NewChapter(reference, stored.Book, verses)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("offline: validate embedded chapter: %w", err)
	}
	return chapter, nil
}
