package docximport

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

const maxBiblePassages = 20

var bibleReferencePattern = regexp.MustCompile(`^(.+?)\s+(\d+):(\d+)(?:\s*[-–—]\s*(\d+))?$`)

func splitBibleReferences(text string) []string {
	var references []string
	for _, line := range strings.Split(text, "\n") {
		for _, item := range strings.Split(line, ";") {
			if value := strings.TrimSpace(item); value != "" {
				references = append(references, value)
			}
		}
	}
	return references
}

func parseBibleReference(reference, scriptureText string) (BiblePassageImport, error) {
	match := bibleReferencePattern.FindStringSubmatch(strings.TrimSpace(reference))
	if match == nil {
		return BiblePassageImport{}, fmt.Errorf("некорректная библейская ссылка %q; ожидается формат «Книга глава:стих»", reference)
	}
	chapter, errChapter := strconv.Atoi(match[2])
	startVerse, errStart := strconv.Atoi(match[3])
	endVerse := startVerse
	var errEnd error
	if match[4] != "" {
		endVerse, errEnd = strconv.Atoi(match[4])
	}
	if errChapter != nil || errStart != nil || errEnd != nil || chapter <= 0 || startVerse <= 0 || endVerse < startVerse {
		return BiblePassageImport{}, fmt.Errorf("некорректный диапазон в библейской ссылке %q", reference)
	}
	passage := BiblePassageImport{
		Reference: reference, BookName: strings.TrimSpace(match[1]),
		Chapter: chapter, StartVerse: startVerse, EndVerse: endVerse,
	}
	if scriptureText != "" {
		value := scriptureText
		passage.PassageText = &value
	}
	return passage, nil
}
