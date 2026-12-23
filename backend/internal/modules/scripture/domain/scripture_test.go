package domain

import (
	"errors"
	"testing"
)

func TestParseTranslationCodeDefaultsToSynodal(t *testing.T) {
	for _, input := range []string{"", " syn ", "SYNODAL", "Синодальный перевод", "Синодальная редакция"} {
		got, err := ParseTranslationCode(input)
		if err != nil {
			t.Fatalf("ParseTranslationCode(%q): %v", input, err)
		}
		if got != SynodalTranslationCode {
			t.Fatalf("ParseTranslationCode(%q) = %q, want %q", input, got, SynodalTranslationCode)
		}
	}
}

func TestParseTranslationCodeRejectsUnsupportedTranslation(t *testing.T) {
	if _, err := ParseTranslationCode("KJV"); !errors.Is(err, ErrUnsupportedTranslation) {
		t.Fatalf("expected ErrUnsupportedTranslation, got %v", err)
	}
}

func TestNewChapterReferenceValidatesIdentity(t *testing.T) {
	ref, err := NewChapterReference(43, 3, "")
	if err != nil {
		t.Fatalf("NewChapterReference: %v", err)
	}
	if ref.TranslationCode != SynodalTranslationCode || ref.BookID != 43 || ref.ChapterNumber != 3 {
		t.Fatalf("unexpected reference: %+v", ref)
	}
	if _, err := NewChapterReference(67, 1, "synodal"); !errors.Is(err, ErrInvalidChapterReference) {
		t.Fatalf("expected invalid reference, got %v", err)
	}
}

func TestChapterValidateRequiresSequentialVerses(t *testing.T) {
	ref, err := NewChapterReference(43, 3, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	chapter, err := NewChapter(ref, "Иоанна", []Verse{
		{Number: 1, Text: "В начале было Слово."},
		{Number: 2, Text: "Оно было у Бога."},
	})
	if err != nil {
		t.Fatalf("NewChapter: %v", err)
	}
	if err := chapter.Validate(); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	chapter.Verses[1].Number = 3
	if err := chapter.Validate(); !errors.Is(err, ErrInvalidChapter) {
		t.Fatalf("expected ErrInvalidChapter for non-sequential verses, got %v", err)
	}
}

func TestChapterCloneCopiesMutableFields(t *testing.T) {
	ref, _ := NewChapterReference(1, 1, "synodal")
	copyright := "source notice"
	chapter, err := NewChapter(ref, "Бытие", []Verse{{Number: 1, Text: "Текст"}})
	if err != nil {
		t.Fatal(err)
	}
	chapter.Source.Copyright = &copyright
	clone := chapter.Clone()
	clone.Verses[0].Text = "Изменено"
	*clone.Source.Copyright = "другое"
	if chapter.Verses[0].Text != "Текст" || *chapter.Source.Copyright != "source notice" {
		t.Fatal("Clone shares mutable chapter data with the original")
	}
}

func TestChapterAndTelegraphChecksumsAreSeparateTypes(t *testing.T) {
	chapterChecksum := NewContentChecksum([]byte("normalized chapter text"))
	pageChecksum := NewTelegraphContentChecksum([]byte("[{\"tag\":\"p\",\"children\":[\"text\"]}]"))
	if err := chapterChecksum.Validate(); err != nil {
		t.Fatalf("chapter checksum: %v", err)
	}
	if err := pageChecksum.Validate(); err != nil {
		t.Fatalf("Telegraph checksum: %v", err)
	}
	if string(chapterChecksum) == string(pageChecksum) {
		t.Fatal("test payloads unexpectedly produced identical checksums")
	}
}

func TestTelegraphLinkRequiresCanonicalHTTPSURL(t *testing.T) {
	ref, _ := NewChapterReference(43, 3, "synodal")
	pageChecksum := NewTelegraphContentChecksum([]byte("nodes"))
	valid := TelegraphLink{Reference: ref, PageContentChecksum: pageChecksum, PageURL: "https://telegra.ph/John-3-01-01"}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid link rejected: %v", err)
	}
	invalid := valid
	invalid.PageURL = "https://example.com/page"
	if !errors.Is(invalid.Validate(), ErrInvalidTelegraphLink) {
		t.Fatalf("expected ErrInvalidTelegraphLink, got %v", invalid.Validate())
	}
}
