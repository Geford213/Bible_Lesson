package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const maxLessonsResponseBytes = 1 << 20

type ImportDraftLessonParams struct {
	Title            string                `json:"title"`
	Description      *string               `json:"description,omitempty"`
	Questions        []ImportDraftQuestion `json:"questions"`
	CreatedByStaffID int64                 `json:"created_by_staff_id"`
}

type ImportDraftQuestion struct {
	Number              int                 `json:"number"`
	Prompt              string              `json:"prompt"`
	AnswerType          string              `json:"answer_type"`
	ExpectedAnswer      string              `json:"expected_answer,omitempty"`
	ExpectedExplanation *string             `json:"expected_explanation,omitempty"`
	Note                *string             `json:"note,omitempty"`
	Options             []ImportDraftOption `json:"options"`
	BiblePassages       []BiblePassage      `json:"bible_passages"`
}

type ImportDraftOption struct {
	Text      string `json:"text"`
	IsCorrect bool   `json:"is_correct"`
}

type BiblePassage struct {
	BookName    string  `json:"book_name"`
	Chapter     int     `json:"chapter"`
	StartVerse  int     `json:"start_verse"`
	EndVerse    int     `json:"end_verse"`
	PassageText *string `json:"passage_text,omitempty"`
}

type LessonsClient struct {
	baseURL string
	token   string
	http    *http.Client
}

type LessonsResponseError struct {
	StatusCode int
	Body       []byte
}

func (e *LessonsResponseError) Error() string {
	return fmt.Sprintf("Lessons Service returned HTTP %d", e.StatusCode)
}

func NewLessonsClient(baseURL, token string, httpClient *http.Client) (*LessonsClient, error) {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(token) == "" {
		return nil, errors.New("Lessons Service URL and internal token are required")
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	} else {
		clone := *httpClient
		httpClient = &clone
	}
	// Do not forward the internal service token to a redirect target.
	httpClient.CheckRedirect = func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	}
	return &LessonsClient{baseURL: strings.TrimRight(baseURL, "/"), token: token, http: httpClient}, nil
}

// ImportDraftLesson uses only the internal Authoring API. This service never
// connects to Lessons storage or synthesizes a successful response.
func (c *LessonsClient) ImportDraftLesson(ctx context.Context, courseID int64, params ImportDraftLessonParams) (json.RawMessage, error) {
	payload, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("encode draft lesson: %w", err)
	}
	endpoint := c.baseURL + "/internal/v1/lessons/courses/" + strconv.FormatInt(courseID, 10) + "/authoring/import-draft"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set(internalTokenHeader, c.token)

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("Lessons Service request failed: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxLessonsResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Lessons Service response: %w", err)
	}
	if len(body) > maxLessonsResponseBytes {
		return nil, errors.New("Lessons Service response exceeds size limit")
	}
	if resp.StatusCode != http.StatusCreated {
		return nil, &LessonsResponseError{StatusCode: resp.StatusCode, Body: body}
	}

	var created struct {
		ID              int64             `json:"id"`
		CourseID        int64             `json:"course_id"`
		CourseTitle     string            `json:"course_title"`
		Position        *int              `json:"position"`
		LessonVersionID int64             `json:"lesson_version_id"`
		VersionNumber   *int              `json:"version_number"`
		Title           string            `json:"title"`
		QuestionCount   *int              `json:"question_count"`
		Questions       []json.RawMessage `json:"questions"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		return nil, fmt.Errorf("Lessons Service returned malformed created lesson: %w", err)
	}
	if created.ID <= 0 || created.CourseID != courseID || created.CourseTitle == "" ||
		created.Position == nil || *created.Position <= 0 || created.LessonVersionID <= 0 ||
		created.VersionNumber == nil || *created.VersionNumber <= 0 || created.Title != params.Title ||
		created.QuestionCount == nil || *created.QuestionCount != len(params.Questions) ||
		created.Questions == nil || len(created.Questions) != 0 {
		return nil, errors.New("Lessons Service returned an incomplete or inconsistent created lesson")
	}
	return json.RawMessage(body), nil
}

func (c *LessonsClient) Ready(ctx context.Context) error {
	return checkReady(ctx, c.http, c.baseURL)
}
