package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
)

type fakeDB struct {
	row       pgx.Row
	rowQuery  string
	rowArgs   []any
	execQuery string
	execArgs  []any
	execErr   error
}

func (db *fakeDB) QueryRow(_ context.Context, query string, args ...any) pgx.Row {
	db.rowQuery = query
	db.rowArgs = append([]any(nil), args...)
	return db.row
}

func (db *fakeDB) Exec(_ context.Context, query string, args ...any) (pgconn.CommandTag, error) {
	db.execQuery = query
	db.execArgs = append([]any(nil), args...)
	return pgconn.NewCommandTag("INSERT 0 1"), db.execErr
}

type fakeRow struct {
	values []any
	err    error
}

func (row fakeRow) Scan(dest ...any) error {
	if row.err != nil {
		return row.err
	}
	if len(dest) != len(row.values) {
		return errors.New("unexpected scan destination count")
	}
	for index, target := range dest {
		destination := reflect.ValueOf(target)
		if destination.Kind() != reflect.Ptr || destination.IsNil() {
			return errors.New("scan target must be a non-nil pointer")
		}
		source := reflect.ValueOf(row.values[index])
		if !source.IsValid() || !source.Type().AssignableTo(destination.Elem().Type()) {
			return errors.New("scan value type does not match destination")
		}
		destination.Elem().Set(source)
	}
	return nil
}

func newReference(t *testing.T) domain.ChapterReference {
	t.Helper()
	reference, err := domain.NewChapterReference(43, 3, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	return reference
}

func newChapter(t *testing.T, reference domain.ChapterReference) domain.Chapter {
	t.Helper()
	chapter, err := domain.NewChapter(reference, "Иоанна", []domain.Verse{
		{Number: 1, Text: "Первый стих."},
		{Number: 2, Text: "Второй стих."},
	})
	if err != nil {
		t.Fatal(err)
	}
	chapter.Source = domain.SourceMetadata{Provider: "midvash", Version: "synodal"}
	chapter.ContentChecksum = domain.NewContentChecksum([]byte("canonical chapter text"))
	chapter.FetchedAt = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	return chapter
}

func TestChapterStoreGetChapter(t *testing.T) {
	reference := newReference(t)
	chapter := newChapter(t, reference)
	verses, err := json.Marshal([]storedVerse{
		{Number: 1, Text: "Первый стих."},
		{Number: 2, Text: "Второй стих."},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	db := &fakeDB{row: fakeRow{values: []any{
		"synodal",
		int16(43),
		"Иоанна",
		int16(3),
		verses,
		"midvash",
		"synodal",
		pgtype.Text{String: "Public Domain", Valid: true},
		string(chapter.ContentChecksum),
		now,
		now,
		now,
	}}}
	store := NewChapterStore(db)

	got, err := store.GetChapter(context.Background(), reference)
	if err != nil {
		t.Fatalf("GetChapter: %v", err)
	}
	if got.Reference != reference || got.BookName != "Иоанна" || got.Source.Provider != "midvash" {
		t.Fatalf("unexpected chapter: %+v", got)
	}
	if got.Source.Copyright == nil || *got.Source.Copyright != "Public Domain" {
		t.Fatalf("copyright was not restored: %+v", got.Source)
	}
	if got.ContentChecksum != chapter.ContentChecksum || len(got.Verses) != 2 || got.Verses[1].Number != 2 {
		t.Fatalf("unexpected chapter content: %+v", got)
	}
	if !strings.Contains(db.rowQuery, "FROM bible_chapters") ||
		db.rowArgs[0] != "synodal" || db.rowArgs[1] != 43 || db.rowArgs[2] != 3 {
		t.Fatalf("unexpected query or args: %q %+v", db.rowQuery, db.rowArgs)
	}
}

func TestChapterStoreMapsMissingRows(t *testing.T) {
	store := NewChapterStore(&fakeDB{row: fakeRow{err: pgx.ErrNoRows}})
	_, err := store.GetChapter(context.Background(), newReference(t))
	if !errors.Is(err, domain.ErrChapterNotFound) {
		t.Fatalf("expected ErrChapterNotFound, got %v", err)
	}
}

func TestChapterStoreSaveChapterUsesIdempotentUpsert(t *testing.T) {
	reference := newReference(t)
	chapter := newChapter(t, reference)
	copyright := " Public Domain "
	chapter.Source.Copyright = &copyright
	db := &fakeDB{}
	store := NewChapterStore(db)

	if err := store.SaveChapter(context.Background(), chapter); err != nil {
		t.Fatalf("SaveChapter: %v", err)
	}
	if !strings.Contains(db.execQuery, "ON CONFLICT (translation_code, book_id, chapter_number)") ||
		!strings.Contains(db.execQuery, "IS DISTINCT FROM") {
		t.Fatalf("upsert is not idempotent: %s", db.execQuery)
	}
	if len(db.execArgs) != 10 {
		t.Fatalf("got %d SQL args, want 10", len(db.execArgs))
	}
	if db.execArgs[0] != "synodal" || db.execArgs[1] != 43 ||
		db.execArgs[2] != "Иоанна" || db.execArgs[3] != 3 ||
		db.execArgs[5] != "midvash" || db.execArgs[6] != "synodal" ||
		db.execArgs[7] != "Public Domain" ||
		db.execArgs[8] != string(chapter.ContentChecksum) {
		t.Fatalf("unexpected SQL arguments: %#v", db.execArgs)
	}
	versesJSON, ok := db.execArgs[4].(string)
	if !ok {
		t.Fatalf("verses JSON argument has type %T", db.execArgs[4])
	}
	var saved []storedVerse
	if err := json.Unmarshal([]byte(versesJSON), &saved); err != nil {
		t.Fatalf("unmarshal stored verses: %v", err)
	}
	if len(saved) != 2 || saved[0].Number != 1 || saved[0].Text != "Первый стих." {
		t.Fatalf("unexpected serialized verses: %+v", saved)
	}
}

func TestChapterStoreRejectsOfflineChapterAndMissingChecksum(t *testing.T) {
	reference := newReference(t)
	store := NewChapterStore(&fakeDB{})

	offline, err := domain.NewChapter(reference, "Иоанна", []domain.Verse{{Number: 1, Text: "Локальный стих."}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.SaveChapter(context.Background(), offline); !errors.Is(err, domain.ErrInvalidChapter) {
		t.Fatalf("expected offline chapter to be rejected, got %v", err)
	}

	withoutChecksum := newChapter(t, reference)
	withoutChecksum.ContentChecksum = ""
	if err := store.SaveChapter(context.Background(), withoutChecksum); !errors.Is(err, domain.ErrInvalidChapter) {
		t.Fatalf("expected missing checksum to be rejected, got %v", err)
	}
}

func TestChapterStoreValidatesReferenceBeforeQuery(t *testing.T) {
	db := &fakeDB{}
	store := NewChapterStore(db)
	invalid := domain.ChapterReference{TranslationCode: domain.SynodalTranslationCode, BookID: 0, ChapterNumber: 1}
	if _, err := store.GetChapter(context.Background(), invalid); !errors.Is(err, domain.ErrInvalidChapterReference) {
		t.Fatalf("expected invalid reference error, got %v", err)
	}
	if db.rowQuery != "" {
		t.Fatal("database was queried for an invalid reference")
	}
}
