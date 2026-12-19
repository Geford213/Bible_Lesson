package docximport

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strconv"
	"strings"
)

var (
	ErrInvalidLessonStructure = errors.New("invalid lesson document structure")
	questionHeaderPattern     = regexp.MustCompile(`^Вопрос\s+([^:]+):\s*(.*)$`)
	lessonTitlePrefixPattern  = regexp.MustCompile(`(?i)^Урок\s+\d+\s*[.:—–-]?\s*`)
	markdownHeadingPattern    = regexp.MustCompile(`^#{1,6}\s+`)
	introHeaderPattern        = regexp.MustCompile(`(?i)^Введение(?:\s*:\s*(.*))?$`)
	answerMarkerPattern       = regexp.MustCompile(`^\s*\[\s*(.*?)\s*\]\s*(.*?)\s*$`)
)

const (
	maxLessonTitleBytes    = 200
	maxLessonIntroBytes    = 4000
	maxQuestionPromptBytes = 4000
	maxQuestionTextBytes   = 4000
	maxQuestionsPerLesson  = 200
	maxOptionsPerQuestion  = 20
	maxOptionTextBytes     = 1000
)

// LessonImport is a fully validated, in-memory lesson representation.
// Parsing does not write to the database or publish lesson content.
type LessonImport struct {
	Title       string
	Description *string
	Questions   []QuestionImport
}

// QuestionImport contains one question and the materials explicitly found in the document.
type QuestionImport struct {
	Number              int
	Prompt              string
	AnswerType          string
	ExpectedAnswer      string
	ExpectedExplanation *string
	Note                *string
	Options             []OptionImport
	BiblePassages       []BiblePassageImport
	bibleReferences     string
	scriptureText       string
	seenFields          map[string]bool
	choiceMarkerType    string
}

type OptionImport struct {
	Text      string
	IsCorrect bool
}

type BiblePassageImport struct {
	Reference   string
	BookName    string
	Chapter     int
	StartVerse  int
	EndVerse    int
	PassageText *string
}

// ParseLesson parses text extracted from DOCX using the labels used in biblical lessons.
// It validates the complete lesson before returning an import representation.

func ParseLesson(text string) (LessonImport, error) {
	if strings.TrimSpace(text) == "" || len(text) > maxExtractedBytes {
		if len(text) > maxExtractedBytes {
			return LessonImport{}, ErrTooLarge
		}
		return LessonImport{}, lessonError(0, "документ пуст")
	}

	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	titleSeen, introSeen, introEnded := false, false, false
	var result LessonImport
	var intro []string
	var current *QuestionImport
	var currentField string

	finishQuestion := func() error {
		if current == nil {
			return nil
		}
		if err := validateImportedQuestion(current); err != nil {
			return err
		}
		result.Questions = append(result.Questions, *current)
		current = nil
		currentField = ""
		if len(result.Questions) > maxQuestionsPerLesson {
			return lessonError(0, fmt.Sprintf("превышено максимальное количество вопросов (%d)", maxQuestionsPerLesson))
		}
		return nil
	}

	for lineIndex, rawLine := range lines {
		line := normalizeDOCXLine(rawLine)
		if line == "" {
			if current != nil && currentField != "" {
				appendQuestionFieldLine(current, currentField, "")
			} else if introSeen && !introEnded {
				intro = append(intro, "")
			}
			continue
		}

		if strings.HasPrefix(line, "Название урока:") {
			if titleSeen || len(result.Questions) > 0 || current != nil {
				return LessonImport{}, lessonError(0, "название урока повторяется или находится не в начале документа")
			}
			title := strings.TrimSpace(strings.TrimPrefix(line, "Название урока:"))
			if title == "" || len(title) > maxLessonTitleBytes {
				return LessonImport{}, lessonError(0, "название урока отсутствует или превышает допустимую длину")
			}
			result.Title = title
			titleSeen = true
			continue
		}

		// Обычный DOCX использует заголовок «Урок 01. ...» без текстовой метки.
		if !titleSeen && !introSeen && current == nil && len(result.Questions) == 0 {
			title := strings.TrimSpace(lessonTitlePrefixPattern.ReplaceAllString(line, ""))
			if title != line {
				if title == "" || len(title) > maxLessonTitleBytes {
					return LessonImport{}, lessonError(0, "название урока отсутствует или превышает допустимую длину")
				}
				result.Title = title
				titleSeen = true
				continue
			}
		}

		introValue, isIntroHeader := "", false
		if strings.HasPrefix(line, "Вводный текст:") {
			introValue = strings.TrimSpace(strings.TrimPrefix(line, "Вводный текст:"))
			isIntroHeader = true
		} else if match := introHeaderPattern.FindStringSubmatch(line); match != nil {
			introValue = strings.TrimSpace(match[1])
			isIntroHeader = true
		}
		if isIntroHeader {
			if !titleSeen || introSeen || current != nil || len(result.Questions) > 0 {
				return LessonImport{}, lessonError(0, "поле «Вводный текст» повторяется или расположено неверно")
			}
			introSeen = true
			introEnded = false
			if introValue != "" {
				intro = append(intro, introValue)
			}
			continue
		}

		if strings.HasPrefix(line, "Вопрос") {
			match := questionHeaderPattern.FindStringSubmatch(line)
			if match == nil {
				return LessonImport{}, lessonError(0, fmt.Sprintf("строка %d: некорректный маркер вопроса", lineIndex+1))
			}
			if !titleSeen {
				return LessonImport{}, lessonError(0, "отсутствует название урока перед вопросами")
			}
			if err := finishQuestion(); err != nil {
				return LessonImport{}, err
			}
			numberText := strings.TrimSpace(match[1])
			number, err := strconv.Atoi(numberText)
			if err != nil || number <= 0 {
				return LessonImport{}, lessonError(0, fmt.Sprintf("некорректный номер вопроса %q", numberText))
			}
			for _, existing := range result.Questions {
				if existing.Number == number {
					return LessonImport{}, lessonError(number, "номер вопроса повторяется")
				}
			}
			prompt := strings.TrimSpace(match[2])
			if prompt == "" || len(prompt) > maxQuestionPromptBytes {
				return LessonImport{}, lessonError(number, "формулировка вопроса отсутствует или слишком длинная")
			}
			current = &QuestionImport{Number: number, Prompt: prompt, seenFields: make(map[string]bool)}
			currentField = ""
			introEnded = true
			continue
		}

		if current == nil {
			if !titleSeen {
				return LessonImport{}, lessonError(0, fmt.Sprintf("строка %d: ожидается «Название урока:»", lineIndex+1))
			}
			if introSeen && !introEnded {
				intro = append(intro, line)
				continue
			}
			return LessonImport{}, lessonError(0, fmt.Sprintf("строка %d: текст не относится ни к одному полю", lineIndex+1))
		}

		if fieldName, value, ok := parseQuestionField(line); ok {
			if current.seenFields[fieldName] {
				return LessonImport{}, lessonError(current.Number, fmt.Sprintf("поле «%s» повторяется", fieldName))
			}
			current.seenFields[fieldName] = true
			currentField = fieldName
			if value != "" {
				appendQuestionFieldLine(current, currentField, value)
			}
			continue
		}

		if strings.HasPrefix(line, "[") {
			match := answerMarkerPattern.FindStringSubmatch(line)
			if match == nil {
				return LessonImport{}, lessonError(current.Number, "некорректный маркер варианта ответа")
			}
			marker := strings.ToLower(strings.Join(strings.Fields(match[1]), " "))
			markerType := ""
			isCorrect := false
			switch marker {
			case "":
			case "правильный ответ":
				markerType, isCorrect = "single_choice", true
			case "правильные ответы":
				markerType, isCorrect = "multiple_choice", true
			default:
				return LessonImport{}, lessonError(current.Number, fmt.Sprintf("неизвестный маркер ответа [%s]", match[1]))
			}
			if markerType != "" {
				if current.choiceMarkerType != "" && current.choiceMarkerType != markerType {
					current.choiceMarkerType = "mixed_choice"
				} else if current.choiceMarkerType == "" {
					current.choiceMarkerType = markerType
				}
			}
			optionText := strings.TrimSpace(match[2])
			if optionText == "" {
				return LessonImport{}, lessonError(current.Number, "вариант ответа пуст")
			}
			if len(optionText) > maxOptionTextBytes {
				return LessonImport{}, lessonError(current.Number, "текст варианта ответа слишком длинный")
			}
			if len(current.Options) >= maxOptionsPerQuestion {
				return LessonImport{}, lessonError(current.Number, fmt.Sprintf("превышено максимальное количество вариантов (%d)", maxOptionsPerQuestion))
			}
			current.Options = append(current.Options, OptionImport{Text: optionText, IsCorrect: isCorrect})
			currentField = ""
			continue
		}

		if currentField == "" {
			return LessonImport{}, lessonError(current.Number, fmt.Sprintf("строка %d: текст не распознан как поле или вариант ответа", lineIndex+1))
		}
		appendQuestionFieldLine(current, currentField, line)
	}

	if !titleSeen {
		return LessonImport{}, lessonError(0, "отсутствует название урока")
	}
	if err := finishQuestion(); err != nil {
		return LessonImport{}, err
	}
	if introSeen {
		value := strings.TrimSpace(strings.Join(intro, "\n"))
		if value == "" {
			return LessonImport{}, lessonError(0, "поле «Вводный текст» пусто")
		}
		if len(value) > maxLessonIntroBytes {
			return LessonImport{}, lessonError(0, "вводный текст превышает допустимую длину")
		}
		result.Description = &value
	}
	if len(result.Questions) == 0 {
		return LessonImport{}, lessonError(0, "документ не содержит вопросов")
	}
	return result, nil
}

func normalizeDOCXLine(raw string) string {
	line := strings.TrimSpace(html.UnescapeString(raw))
	line = markdownHeadingPattern.ReplaceAllString(line, "")
	line = strings.TrimSpace(line)
	// Поддерживаем текст, скопированный из Markdown-представления исходного DOCX.
	line = strings.ReplaceAll(line, "**", "")
	line = strings.ReplaceAll(line, "__", "")
	line = strings.ReplaceAll(line, "\u00a0", " ")
	return strings.TrimSpace(line)
}

func parseQuestionField(line string) (name, value string, ok bool) {
	fields := []string{
		"Библейские ссылки:",
		"Текст Писания:",
		"Предполагаемый ответ:",
		"Объяснение:",
		"Пометка:",
	}
	for _, field := range fields {
		if strings.HasPrefix(line, field) {
			return strings.TrimSuffix(field, ":"), strings.TrimSpace(strings.TrimPrefix(line, field)), true
		}
	}
	return "", "", false
}

func appendQuestionFieldLine(question *QuestionImport, field, line string) {
	switch field {
	case "Библейские ссылки":
		question.bibleReferences = appendTextLine(question.bibleReferences, line)
	case "Текст Писания":
		question.scriptureText = appendTextLine(question.scriptureText, line)
	case "Предполагаемый ответ":
		question.ExpectedAnswer = appendTextLine(question.ExpectedAnswer, line)
	case "Объяснение":
		value := ""
		if question.ExpectedExplanation != nil {
			value = *question.ExpectedExplanation
		}
		value = appendTextLine(value, line)
		question.ExpectedExplanation = &value
	case "Пометка":
		value := ""
		if question.Note != nil {
			value = *question.Note
		}
		value = appendTextLine(value, line)
		question.Note = &value
	}
}

func appendTextLine(existing, line string) string {
	if existing == "" {
		return line
	}
	if line == "" {
		return existing + "\n"
	}
	return existing + "\n" + line
}
