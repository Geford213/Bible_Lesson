package client

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestImportDraftLessonMatchesLessonsInternalContract(t *testing.T) {
	var sawRequest bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sawRequest = true
		if r.Method != http.MethodPost || r.URL.Path != "/internal/v1/lessons/courses/17/authoring/import-draft" {
			t.Errorf("unexpected Lessons request: %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get(internalTokenHeader); got != "service-secret" {
			t.Errorf("internal token = %q, want service-secret", got)
		}
		var payload ImportDraftLessonParams
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatalf("decode import payload: %v", err)
		}
		if payload.Title != "Imported lesson" || payload.CreatedByStaffID != 42 || len(payload.Questions) != 1 {
			t.Errorf("unexpected import payload: %+v", payload)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": 31, "course_id": 17, "course_title": "Course", "position": 3,
			"lesson_version_id": 44, "version_number": 1, "title": "Imported lesson",
			"question_count": 1, "questions": []any{},
		})
	}))
	defer server.Close()

	lessons, err := NewLessonsClient(server.URL, "service-secret", server.Client())
	if err != nil {
		t.Fatal(err)
	}
	result, err := lessons.ImportDraftLesson(context.Background(), 17, ImportDraftLessonParams{
		Title: "Imported lesson", CreatedByStaffID: 42,
		Questions: []ImportDraftQuestion{{Number: 1, Prompt: "Question", AnswerType: "text"}},
	})
	if err != nil {
		t.Fatalf("ImportDraftLesson: %v", err)
	}
	if !json.Valid(result) {
		t.Fatalf("result is not valid JSON: %q", result)
	}
	if !sawRequest {
		t.Fatal("Lessons Service was not called")
	}
}

func TestLessonsClientDoesNotFollowRedirects(t *testing.T) {
	var targetRequests int
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		targetRequests++
	}))
	defer target.Close()

	redirect := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/collect", http.StatusFound)
	}))
	defer redirect.Close()

	lessons, err := NewLessonsClient(redirect.URL, "service-secret", redirect.Client())
	if err != nil {
		t.Fatal(err)
	}
	_, err = lessons.ImportDraftLesson(context.Background(), 17, ImportDraftLessonParams{Title: "Draft"})
	if err == nil {
		t.Fatal("expected redirect response to be rejected")
	}
	if targetRequests != 0 {
		t.Fatalf("redirect target received %d request(s), want none", targetRequests)
	}
}
