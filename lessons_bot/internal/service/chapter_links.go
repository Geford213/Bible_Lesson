package service

import (
	"context"
	"fmt"
	"net/http"
	"net/url"

	"github.com/Quantum103/Tele_arch/lessons_bot/internal/models"
)

// CachedChapterURL delegates chapter-page storage to Lessons Service; this process
// never reads Bible chapter tables or creates Telegraph pages directly.
func (c *LessonsClient) CachedChapterURL(ctx context.Context, reference models.ChapterReference) (string, error) {
	query := url.Values{}
	query.Set("translation", reference.Translation)
	var result struct { PageURL string `json:"page_url"` }
	path := fmt.Sprintf("/internal/v1/bible/chapters/%d/%d/telegraph-link?%s", reference.BookID, reference.Chapter, query.Encode())
	err := c.http.doJSON(ctx, http.MethodGet, path, nil, &result, "")
	return result.PageURL, err
}
