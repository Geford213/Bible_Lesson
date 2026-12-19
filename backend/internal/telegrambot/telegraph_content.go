package telegrambot

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/bibletext"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
)

func validateChapterReference(reference ChapterReference) error {
	if reference.BookID < 1 || reference.BookID > 66 || reference.Chapter < 1 {
		return bibletext.ErrInvalidChapter
	}
	translation := strings.ToLower(strings.TrimSpace(reference.Translation))
	switch translation {
	case "", "syn", "synodal", "синодальный", "синодальный перевод":
		return nil
	default:
		return fmt.Errorf("%w: поддерживается только Синодальный перевод", bibletext.ErrInvalidChapter)
	}
}

func bibleChapterToTextChapter(chapter domain.BibleChapter) bibletext.Chapter {
	verses := make([]bibletext.Verse, len(chapter.Verses))
	for index, verse := range chapter.Verses {
		verses[index] = bibletext.Verse{Number: verse.Number, Text: verse.Text}
	}
	return bibletext.Chapter{
		Book:        chapter.BookName,
		Chapter:     chapter.ChapterNumber,
		Translation: "Синодальный перевод",
		Verses:      verses,
	}
}

func telegraphContentSHA256(content []telegraphNode) (string, error) {
	encodedContent, err := json.Marshal(content)
	if err != nil {
		return "", fmt.Errorf("подготовить содержимое Telegraph для вычисления SHA256: %w", err)
	}
	digest := sha256.Sum256(encodedContent)
	return hex.EncodeToString(digest[:]), nil
}

func buildTelegraphChapterContent(chapter bibletext.Chapter) ([]telegraphNode, error) {
	nodes := make([]telegraphNode, 0, len(chapter.Verses))
	for _, verse := range chapter.Verses {
		nodes = append(nodes, telegraphNode{
			Tag:      "p",
			Children: []any{strconv.Itoa(verse.Number) + ". " + verse.Text},
		})
	}

	encoded, err := json.Marshal(nodes)
	if err != nil {
		return nil, fmt.Errorf("подготовить содержимое статьи Telegraph: %w", err)
	}
	if len(encoded) > telegraphContentMax {
		return nil, fmt.Errorf("полный текст главы превышает лимит Telegraph API в 64 КБ")
	}
	return nodes, nil
}

func isTelegraphPageURL(raw string) bool {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Scheme != "https" || parsed.User != nil || strings.Trim(parsed.Path, "/") == "" {
		return false
	}
	host := strings.ToLower(parsed.Hostname())
	return host == "telegra.ph" || host == "graph.org"
}
