package getbible

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/adapters/sourcehttp"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/ports"
)

const defaultBaseURL = "https://api.getbible.net/v2"

type Client struct {
	baseURL    string
	httpClient *http.Client
}

type chapterResponse struct {
	Translation  string  `json:"translation"`
	Abbreviation string  `json:"abbreviation"`
	LanguageCode string  `json:"lang"`
	BookNumber   int     `json:"book_nr"`
	BookName     string  `json:"book_name"`
	Chapter      int     `json:"chapter"`
	Verses       []verse `json:"verses"`
}

type verse struct {
	Chapter int    `json:"chapter"`
	Number  int    `json:"verse"`
	Text    string `json:"text"`
}

var _ ports.ChapterSource = (*Client)(nil)

// NewClient creates a GetBible source adapter. baseURL is injectable for tests;
// an empty value selects the production API.
func NewClient(baseURL string, httpClient *http.Client) (*Client, error) {
	normalized, err := sourcehttp.NormalizeBaseURL(baseURL, defaultBaseURL)
	if err != nil {
		return nil, fmt.Errorf("getbible base URL: %w", err)
	}
	return &Client{
		baseURL:    normalized,
		httpClient: sourcehttp.NewHTTPClient(httpClient),
	}, nil
}

// FetchChapter loads a full chapter and accepts only GetBible's Synodal Translation (1876).
func (c *Client) FetchChapter(ctx context.Context, reference domain.ChapterReference) (domain.Chapter, error) {
	if c == nil {
		return domain.Chapter{}, fmt.Errorf("getbible client is nil")
	}
	if err := reference.Validate(); err != nil {
		return domain.Chapter{}, err
	}

	endpoint, err := url.JoinPath(
		c.baseURL,
		"synodal",
		strconv.Itoa(int(reference.BookID)),
		strconv.Itoa(reference.ChapterNumber)+".json",
	)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("getbible: build chapter URL: %w", err)
	}

	var response chapterResponse
	if err := sourcehttp.FetchJSON(ctx, c.httpClient, endpoint, "GetBible", &response); err != nil {
		return domain.Chapter{}, err
	}
	if response.Translation != "Synodal Translation (1876)" ||
		response.Abbreviation != string(domain.SynodalTranslationCode) ||
		response.LanguageCode != "ru" {
		return domain.Chapter{}, fmt.Errorf("getbible: API returned a translation other than Synodal Translation (1876)")
	}
	if response.BookNumber != int(reference.BookID) || strings.TrimSpace(response.BookName) == "" {
		return domain.Chapter{}, fmt.Errorf("getbible: API returned a different or unnamed book")
	}
	if response.Chapter != reference.ChapterNumber {
		return domain.Chapter{}, fmt.Errorf("getbible: API returned a different chapter")
	}
	if len(response.Verses) == 0 || len(response.Verses) > domain.MaxVersesPerChapter {
		return domain.Chapter{}, fmt.Errorf("getbible: chapter is incomplete or has an invalid verse count")
	}

	verses := make([]domain.Verse, len(response.Verses))
	for index, item := range response.Verses {
		if item.Chapter != reference.ChapterNumber || item.Number != index+1 {
			return domain.Chapter{}, fmt.Errorf("getbible: verse numbering does not match the requested chapter")
		}
		parsed, err := domain.NewVerse(item.Number, item.Text)
		if err != nil {
			return domain.Chapter{}, fmt.Errorf("getbible: invalid verse %d: %w", index+1, err)
		}
		verses[index] = parsed
	}
	chapter, err := domain.NewChapter(reference, strings.TrimSpace(response.BookName), verses)
	if err != nil {
		return domain.Chapter{}, fmt.Errorf("getbible: validate chapter: %w", err)
	}
	chapter.Source = domain.SourceMetadata{
		Provider: "getbible",
		Version:  response.Translation,
	}
	chapter.FetchedAt = time.Now().UTC()
	return chapter, nil
}
