// Package domain contains the business model for Bible chapter retrieval and
// Telegraph publication. It deliberately depends only on the Go standard library.
package domain

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidBook             = errors.New("scripture: invalid Bible book")
	ErrInvalidChapterReference = errors.New("scripture: invalid chapter reference")
	ErrUnsupportedTranslation  = errors.New("scripture: unsupported translation")
	ErrInvalidChapter          = errors.New("scripture: invalid chapter")
	ErrInvalidVerse            = errors.New("scripture: invalid verse")
	ErrInvalidChecksum         = errors.New("scripture: invalid SHA-256 checksum")
	ErrInvalidTelegraphLink    = errors.New("scripture: invalid Telegraph link")
	ErrChapterNotFound         = errors.New("scripture: chapter not found")
	ErrTelegraphLinkNotFound   = errors.New("scripture: Telegraph link not found")
	ErrNoPendingTelegraphJobs  = errors.New("scripture: no pending Telegraph jobs")
	ErrTelegraphLeaseConflict  = errors.New("scripture: Telegraph job lease was lost")
)

const (
	FirstBookID         = 1
	LastBookID          = 66
	MaxVersesPerChapter = 200

	SynodalTranslationCode TranslationCode = "synodal"
	SynodalTranslationName                 = "Синодальный перевод"
)

// BookID is the canonical one-based ID of a book in the supported 66-book canon.
type BookID int

// NewBookID validates and converts an integer book identifier.
func NewBookID(value int) (BookID, error) {
	id := BookID(value)
	if err := id.Validate(); err != nil {
		return 0, err
	}
	return id, nil
}

// Validate reports whether id belongs to the supported 66-book canon.
func (id BookID) Validate() error {
	if id < FirstBookID || id > LastBookID {
		return fmt.Errorf("%w: id must be between %d and %d", ErrInvalidBook, FirstBookID, LastBookID)
	}
	return nil
}

// Book is the display identity of a canonical Bible book.
type Book struct {
	ID   BookID
	Name string
}

// NewBook creates a book with a valid canonical ID and non-empty display name.
func NewBook(id int, name string) (Book, error) {
	bookID, err := NewBookID(id)
	if err != nil {
		return Book{}, err
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return Book{}, fmt.Errorf("%w: name is required", ErrInvalidBook)
	}
	return Book{ID: bookID, Name: name}, nil
}

// TranslationCode identifies a Bible translation supported by Scripture.
type TranslationCode string

// ParseTranslationCode normalizes supported names and abbreviations. An empty
// value intentionally resolves to the platform's current default: Synodal.
func ParseTranslationCode(value string) (TranslationCode, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	normalized = strings.ReplaceAll(normalized, "ё", "е")
	switch normalized {
	case "", "syn", "synodal", "синодальный", "синодальный перевод":
		return SynodalTranslationCode, nil
	default:
		if strings.Contains(normalized, "синод") {
			return SynodalTranslationCode, nil
		}
		return "", fmt.Errorf("%w: %q", ErrUnsupportedTranslation, value)
	}
}

// Validate reports whether the code is a supported translation code.
func (code TranslationCode) Validate() error {
	if code != SynodalTranslationCode {
		return fmt.Errorf("%w: %q", ErrUnsupportedTranslation, code)
	}
	return nil
}

func (code TranslationCode) String() string { return string(code) }

// ChapterReference uniquely identifies a chapter within a translation.
type ChapterReference struct {
	TranslationCode TranslationCode
	BookID          BookID
	ChapterNumber   int
}

// NewChapterReference constructs and validates a chapter reference. A blank
// translation is normalized to Synodal for backwards compatibility.
func NewChapterReference(bookID, chapterNumber int, translation string) (ChapterReference, error) {
	id, err := NewBookID(bookID)
	if err != nil {
		return ChapterReference{}, fmt.Errorf("%w: %v", ErrInvalidChapterReference, err)
	}
	code, err := ParseTranslationCode(translation)
	if err != nil {
		return ChapterReference{}, fmt.Errorf("%w: %v", ErrInvalidChapterReference, err)
	}
	reference := ChapterReference{
		TranslationCode: code,
		BookID:          id,
		ChapterNumber:   chapterNumber,
	}
	if err := reference.Validate(); err != nil {
		return ChapterReference{}, err
	}
	return reference, nil
}

// Validate reports whether all components of the reference are valid.
func (reference ChapterReference) Validate() error {
	if err := reference.BookID.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidChapterReference, err)
	}
	if reference.ChapterNumber < 1 {
		return fmt.Errorf("%w: chapter number must be positive", ErrInvalidChapterReference)
	}
	if err := reference.TranslationCode.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidChapterReference, err)
	}
	return nil
}

// Verse is one numbered, non-empty verse in a chapter.
type Verse struct {
	Number int
	Text   string
}

// NewVerse constructs a verse after validating its number and text.
func NewVerse(number int, text string) (Verse, error) {
	verse := Verse{Number: number, Text: text}
	if err := verse.Validate(); err != nil {
		return Verse{}, err
	}
	return verse, nil
}

// Validate reports whether the verse has a positive number and valid UTF-8 text.
func (verse Verse) Validate() error {
	if verse.Number < 1 || strings.TrimSpace(verse.Text) == "" || !utf8.ValidString(verse.Text) {
		return fmt.Errorf("%w: number must be positive and text must be non-empty UTF-8", ErrInvalidVerse)
	}
	return nil
}

// SourceMetadata records the provider details required to audit imported text.
// A chapter may have empty metadata when it comes from an offline fallback.
type SourceMetadata struct {
	Provider  string
	Version   string
	Copyright *string
}

func (metadata SourceMetadata) validate() error {
	provider := strings.TrimSpace(metadata.Provider)
	version := strings.TrimSpace(metadata.Version)
	if (provider == "") != (version == "") {
		return fmt.Errorf("%w: source provider and version must be specified together", ErrInvalidChapter)
	}
	return nil
}

// ContentChecksum is the SHA-256 digest of normalized chapter text.
// It is intentionally a different type from TelegraphContentChecksum.
type ContentChecksum string

// TelegraphContentChecksum is the SHA-256 digest of serialized Telegraph nodes.
// It must never be substituted for a chapter text checksum.
type TelegraphContentChecksum string

// NewContentChecksum hashes the supplied canonical chapter-text bytes.
// Callers are responsible for applying the platform's text normalization first.
func NewContentChecksum(canonicalText []byte) ContentChecksum {
	digest := sha256.Sum256(canonicalText)
	return ContentChecksum(hex.EncodeToString(digest[:]))
}

// NewTelegraphContentChecksum hashes the serialized Telegraph content bytes.
func NewTelegraphContentChecksum(serializedNodes []byte) TelegraphContentChecksum {
	digest := sha256.Sum256(serializedNodes)
	return TelegraphContentChecksum(hex.EncodeToString(digest[:]))
}

// ParseContentChecksum validates and normalizes a chapter text checksum.
func ParseContentChecksum(value string) (ContentChecksum, error) {
	normalized, err := normalizeSHA256(value)
	if err != nil {
		return "", err
	}
	return ContentChecksum(normalized), nil
}

// ParseTelegraphContentChecksum validates and normalizes a Telegraph content checksum.
func ParseTelegraphContentChecksum(value string) (TelegraphContentChecksum, error) {
	normalized, err := normalizeSHA256(value)
	if err != nil {
		return "", err
	}
	return TelegraphContentChecksum(normalized), nil
}

func normalizeSHA256(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if len(value) != sha256.Size*2 {
		return "", ErrInvalidChecksum
	}
	if _, err := hex.DecodeString(value); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidChecksum, err)
	}
	return value, nil
}

// Validate checks whether the value is a canonical SHA-256 hexadecimal digest.
func (checksum ContentChecksum) Validate() error {
	_, err := ParseContentChecksum(string(checksum))
	return err
}

// Validate checks whether the value is a canonical SHA-256 hexadecimal digest.
func (checksum TelegraphContentChecksum) Validate() error {
	_, err := ParseTelegraphContentChecksum(string(checksum))
	return err
}

// Chapter is the Scripture aggregate returned by sources and persisted by adapters.
type Chapter struct {
	Reference       ChapterReference
	BookName        string
	Verses          []Verse
	Source          SourceMetadata
	ContentChecksum ContentChecksum
	FetchedAt       time.Time
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// NewChapter constructs an independent chapter value and validates its content.
func NewChapter(reference ChapterReference, bookName string, verses []Verse) (Chapter, error) {
	chapter := Chapter{
		Reference: reference,
		BookName:  strings.TrimSpace(bookName),
		Verses:    append([]Verse(nil), verses...),
	}
	if err := chapter.Validate(); err != nil {
		return Chapter{}, err
	}
	return chapter, nil
}

// Validate checks the chapter identity, book name, source metadata, and verse order.
func (chapter Chapter) Validate() error {
	if err := chapter.Reference.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidChapter, err)
	}
	if strings.TrimSpace(chapter.BookName) == "" {
		return fmt.Errorf("%w: book name is required", ErrInvalidChapter)
	}
	if len(chapter.Verses) == 0 || len(chapter.Verses) > MaxVersesPerChapter {
		return fmt.Errorf("%w: verse count must be between 1 and %d", ErrInvalidChapter, MaxVersesPerChapter)
	}
	if err := chapter.Source.validate(); err != nil {
		return err
	}
	if chapter.ContentChecksum != "" {
		if err := chapter.ContentChecksum.Validate(); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidChapter, err)
		}
	}
	for index, verse := range chapter.Verses {
		if err := verse.Validate(); err != nil {
			return fmt.Errorf("%w: verse %d: %v", ErrInvalidChapter, index+1, err)
		}
		if verse.Number != index+1 {
			return fmt.Errorf("%w: verse numbers must be sequential starting at 1", ErrInvalidChapter)
		}
	}
	return nil
}

// Clone returns a deep copy of the chapter's mutable fields.
func (chapter Chapter) Clone() Chapter {
	chapter.Verses = append([]Verse(nil), chapter.Verses...)
	if chapter.Source.Copyright != nil {
		copyright := *chapter.Source.Copyright
		chapter.Source.Copyright = &copyright
	}
	return chapter
}

// TelegraphLink associates a chapter reference and rendered-page checksum with a URL.
type TelegraphLink struct {
	Reference           ChapterReference
	PageContentChecksum TelegraphContentChecksum
	PageURL             string
	CreatedAt           time.Time
}

// Validate checks the reference, page checksum, and canonical Telegraph URL.
func (link TelegraphLink) Validate() error {
	if err := link.Reference.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTelegraphLink, err)
	}
	if err := link.PageContentChecksum.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidTelegraphLink, err)
	}
	if !IsTelegraphPageURL(link.PageURL) {
		return ErrInvalidTelegraphLink
	}
	return nil
}

// IsTelegraphPageURL reports whether raw is an HTTPS page on an accepted Telegraph host.
func IsTelegraphPageURL(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || parsed.Port() != "" || strings.Trim(parsed.Path, "/") == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "telegra.ph" || host == "graph.org"
}

// TelegraphPreparationJob is a durable queue item owned by one active lease.
type TelegraphPreparationJob struct {
	ID         int64
	Reference  ChapterReference
	Attempts   int
	LeaseToken string
}

// Validate checks the identity and current lease data needed to mutate a claimed job.
func (job TelegraphPreparationJob) Validate() error {
	if job.ID <= 0 || job.Attempts < 1 || strings.TrimSpace(job.LeaseToken) == "" {
		return fmt.Errorf("%w: job ID, attempt count, and lease token are required", ErrTelegraphLeaseConflict)
	}
	if err := job.Reference.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrTelegraphLeaseConflict, err)
	}
	return nil
}
