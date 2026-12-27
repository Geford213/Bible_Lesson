package handlers

import (
	"net/http"

	"github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

func (h *handlers) internalImportDraftLesson(w http.ResponseWriter, r *http.Request) {
	courseID, ok := parsePositiveID(w, r.PathValue("courseID"))
	if !ok {
		return
	}
	var input struct {
		Title            string  `json:"title"`
		Description      *string `json:"description,omitempty"`
		CreatedByStaffID int64   `json:"created_by_staff_id"`
		Questions        []struct {
			Number              int      `json:"number"`
			Prompt              string   `json:"prompt"`
			AnswerType          string   `json:"answer_type"`
			ExpectedAnswer      string   `json:"expected_answer,omitempty"`
			ExpectedExplanation *string  `json:"expected_explanation,omitempty"`
			Note                *string  `json:"note,omitempty"`
			Options             []struct {
				Text      string `json:"text"`
				IsCorrect bool   `json:"is_correct"`
			} `json:"options"`
			BiblePassages []struct {
				BookName    string  `json:"book_name"`
				Chapter     int     `json:"chapter"`
				StartVerse  int     `json:"start_verse"`
				EndVerse    int     `json:"end_verse"`
				PassageText *string `json:"passage_text,omitempty"`
			} `json:"bible_passages"`
		} `json:"questions"`
	}
	if err := decodeJSONBodyWithLimit(w, r, &input, maxStaffAdminBodyBytes); err != nil {
		writeInvalidAdminRequest(w, err)
		return
	}
	params := domain.ImportDraftLessonParams{
		CourseID: courseID,
		Title: input.Title,
		Description: input.Description,
		CreatedByStaffID: input.CreatedByStaffID,
		Questions: make([]domain.ImportDraftQuestionParams, 0, len(input.Questions)),
	}
	for _, imported := range input.Questions {
		question := domain.ImportDraftQuestionParams{
			Number: imported.Number,
			Prompt: imported.Prompt,
			AnswerType: imported.AnswerType,
			ExpectedAnswer: imported.ExpectedAnswer,
			ExpectedExplanation: imported.ExpectedExplanation,
			Note: imported.Note,
			Options: make([]domain.ImportDraftOptionInput, 0, len(imported.Options)),
			BiblePassages: make([]domain.BiblePassageInput, 0, len(imported.BiblePassages)),
		}
		for _, option := range imported.Options {
			question.Options = append(question.Options, domain.ImportDraftOptionInput{
				Text: option.Text,
				IsCorrect: option.IsCorrect,
			})
		}
		for _, passage := range imported.BiblePassages {
			question.BiblePassages = append(question.BiblePassages, domain.BiblePassageInput{
				BookName: passage.BookName,
				Chapter: passage.Chapter,
				StartVerse: passage.StartVerse,
				EndVerse: passage.EndVerse,
				PassageText: passage.PassageText,
			})
		}
		params.Questions = append(params.Questions, question)
	}
	created, err := h.authoring.ImportDraftLesson(r.Context(), params)
	if err != nil {
		h.writeAPIError(w, err, "import DOCX lesson into draft")
		return
	}
	// The importer validates the shape and identifiers of the response. Questions
	// are intentionally omitted here; they remain owned by the Lessons API.
	writeJSON(w, http.StatusCreated, struct {
		ID              int64  `json:"id"`
		CourseID        int64  `json:"course_id"`
		CourseTitle     string `json:"course_title"`
		Position        int    `json:"position"`
		LessonVersionID int64  `json:"lesson_version_id"`
		VersionNumber   int    `json:"version_number"`
		Title           string `json:"title"`
		QuestionCount   int    `json:"question_count"`
		Questions       []any  `json:"questions"`
	}{
		ID: created.ID,
		CourseID: created.CourseID,
		CourseTitle: created.CourseTitle,
		Position: created.Position,
		LessonVersionID: created.LessonVersionID,
		VersionNumber: created.VersionNumber,
		Title: created.Title,
		QuestionCount: created.QuestionCount,
		Questions: []any{},
	})
}
