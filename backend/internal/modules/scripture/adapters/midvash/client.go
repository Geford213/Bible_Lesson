package midvash

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/sourcehttp"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

const defaultBaseURL = "https://api.midvash.com"

type Client struct {
	baseURL    string
	httpClient *http.Client

	mu    sync.Mutex
	books map[domain.BookID]book
}

type booksResponse struct {
	Data []book `json:"data"`
	Meta struct {
		Total int `json:"total"`
	} `json:"meta"`
}

type book struct {
	ID   int `json:"id"`
	Slug struct {
		English string `json:"en"`
	} `json:"slug"`
	Name struct {
		English string `json:"en"`
		Russian string `json:"ru"`
	} `json:"name"`
}

type chapterResponse struct {
	Data struct {
		Version  string   `json:"version"`
		Book     string   `json:"book"`
		BookName string   `json:"bookName"`
		Chapter  int      `json:"chapter"`
		Verse    int      `json:"verse"`
		VerseEnd int      `json:"verseEnd"`
		Verses   []string `json:"verses"`
	} `json:"data"`
	Meta struct {
		Total     int    `json:"total"`
		Copyright string `json:"copyright"`
	} `json:"meta"`
}

var _ ports.ChapterSource = (*Client)(nil)

// NewClient creates a Midvash source adapter. baseURL is injectable for tests;
// an empty value selects the production API.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	normalized, err := sourcehttp.NormalizeBaseURL(baseURL, defaultBaseURL)
	if err != nil {
		return nil, fmt.Errorf("midvash base URL: %w", err)
	}
	return &Client{
		baseURL:    normalized,
		httpClient: sourcehttp.NewHTTPClient(httpClient),
	}, nil
}

// FetchChapter loads a complete Synodal chapter. The book catalog is cached
// after its shape and all canonical IDs have been validated.
func (c *Client) FetchChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	if c == nil {
		return domain.Chapter{}, fmt.Errorf("midvash client is nil")
	}
	if err := reference.Validate(); err != nil {
		return domain.Chapter{}, err
	}

	selectedBook, err := c.getBook(ctx, reference.BookID)
	if err != nil {
		return domain.Chapter{}, err
	}
	endpoint, err := url.JoinPath(
		c.baseURL,
		"v1",
		"synodal",
		selectedBook.Slug.English,
		strconv.Itoa(reference.ChapterNumber),
	)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("midvash: build chapter URL: %w", err)
	}

	var response chapterResponse
	if err := sourcehttp.FetchJSON(ctx, c.httpClient, endpoint, "Midvash", &response); err != nil {
		return domain.Chapter{}, err
	}
	data := response.Data
	if data.Version != string(domain.SynodalTranslationCode) {
		return domain.Chapter{}, fmt.Errorf("midvash: API returned translation %q instead of synodal", data.Version)
	}
	if data.Book != selectedBook.Slug.English ||
		!strings.EqualFold(strings.TrimSpace(data.BookName), selectedBook.Name.English) {
		return domain.Chapter{}, fmt.Errorf("midvash: API returned a different book")
	}
	if data.Chapter != reference.ChapterNumber || data.Verse != 1 || data.VerseEnd != len(data.Verses) {
		return domain.Chapter{}, fmt.Errorf("midvash: chapter number or verse range does not match the request")
	}
	if len(data.Verses) == 0 || len(data.Verses) > domain.MaxVersesPerChapter || response.Meta.Total != len(data.Verses) {
		return domain.Chapter{}, fmt.Errorf("midvash: chapter is incomplete or has an invalid verse count")
	}

	verses := make([]domain.Verse, len(data.Verses))
	for index, text := range data.Verses {
		verse, err := domain.NewVerse(index+1, text)
		if err != nil {
			return domain.Chapter{}, fmt.Errorf("midvash: invalid verse %d: %w", index+1, err)
		}
		verses[index] = verse
	}
	chapter, err := domain.NewChapter(reference, selectedBook.Name.Russian, verses)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("midvash: validate chapter: %w", err)
	}
	chapter.Source = domain.SourceMetadata{
		Provider:  "midvash",
		Version:   data.Version,
		Copyright: normalizeCopyright(response.Meta.Copyright),
	}
	chapter.FetchedAt = time.Now().UTC()
	return chapter, nil
}

func (c *Client) getBook(ctx context.Context, id domain.BookID) (book, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if selected, ok := c.books[id]; ok {
		return selected, nil
	}

	endpoint, err := url.JoinPath(c.baseURL, "v1", "books")
	if err != nil {
		return book{}, fmt.Errorf("midvash: build book catalog URL: %w", err)
	}
	var response booksResponse
	if err := sourcehttp.FetchJSON(ctx, c.httpClient, endpoint, "Midvash", &response); err != nil {
		return book{}, fmt.Errorf("midvash: load book catalog: %w", err)
	}
	if len(response.Data) != domain.LastBookID ||
		(response.Meta.Total != 0 && response.Meta.Total != domain.LastBookID) {
		return book{}, fmt.Errorf("midvash: catalog must contain exactly 66 canonical books")
	}

	catalog := make(map[domain.BookID]book, domain.LastBookID)
	for _, item := range response.Data {
		if item.ID < domain.FirstBookID || item.ID > domain.LastBookID ||
			!validSlug(item.Slug.English) ||
			strings.TrimSpace(item.Name.English) == "" ||
			strings.TrimSpace(item.Name.Russian) == "" {
			return book{}, fmt.Errorf("midvash: catalog contains an invalid book")
		}
		bookID := domain.BookID(item.ID)
		if _, exists := catalog[bookID]; exists {
			return book{}, fmt.Errorf("midvash: catalog contains duplicate book ID %d", item.ID)
		}
		catalog[bookID] = item
	}
	if len(catalog) != domain.LastBookID {
		return book{}, fmt.Errorf("midvash: catalog is incomplete")
	}
	c.books = catalog
	selected, ok := c.books[id]
	if !ok {
		return book{}, fmt.Errorf("midvash: book ID %d is missing from the catalog", id)
	}
	return selected, nil
}

func validSlug(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "-") || strings.HasSuffix(value, "-") {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= '0' && char <= '9') || char == '-' {
			continue
		}
		return false
	}
	return true
}

func normalizeCopyright(value string) *string {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil
	}
	return &value
}
