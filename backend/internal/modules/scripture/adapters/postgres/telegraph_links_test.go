package postgres

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/scripture/domain"
	"github.com/jackc/pgx/v5"
)

func TestTelegraphLinkStoreGetTelegraphLink(t *testing.T) {
	reference, err := domain.NewChapterReference(43, 3, "synodal")
	if err != nil {
		t.Fatal(err)
	}
	checksum := domain.NewTelegraphContentChecksum([]byte("serialized Telegraph nodes"))
	createdAt := time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)
	db := &fakeDB{row: fakeRow{values: []any{
		"synodal",
		int16(43),
		int16(3),
		string(checksum),
		"https://telegra.ph/John-3-01-01",
		createdAt,
	}}}
	store := NewTelegraphLinkStore(db)

	got, err := store.GetTelegraphLink(context.Background(), reference, checksum)
	if err != nil {
		t.Fatalf("GetTelegraphLink: %v", err)
	}
	if got.Reference != reference || got.PageContentChecksum != checksum ||
		got.PageURL != "https://telegra.ph/John-3-01-01" || !got.CreatedAt.Equal(createdAt) {
		t.Fatalf("unexpected Telegraph link: %+v", got)
	}
	if !strings.Contains(db.rowQuery, "FROM bible_chapter_telegraph_links") ||
		len(db.rowArgs) != 4 || db.rowArgs[0] != "synodal" ||
		db.rowArgs[1] != 43 || db.rowArgs[2] != 3 || db.rowArgs[3] != string(checksum) {
		t.Fatalf("unexpected query or args: %q %+v", db.rowQuery, db.rowArgs)
	}
}

func TestTelegraphLinkStoreMapsMissingLink(t *testing.T) {
	reference, _ := domain.NewChapterReference(43, 3, "synodal")
	checksum := domain.NewTelegraphContentChecksum([]byte("serialized nodes"))
	store := NewTelegraphLinkStore(&fakeDB{row: fakeRow{err: pgx.ErrNoRows}})
	if _, err := store.GetTelegraphLink(context.Background(), reference, checksum); !errors.Is(err, domain.ErrTelegraphLinkNotFound) {
		t.Fatalf("expected ErrTelegraphLinkNotFound, got %v", err)
	}
}

func TestTelegraphLinkStoreSaveUsesUniqueIdempotentInsert(t *testing.T) {
	reference, _ := domain.NewChapterReference(43, 3, "synodal")
	checksum := domain.NewTelegraphContentChecksum([]byte("serialized nodes"))
	link := domain.TelegraphLink{
		Reference:           reference,
		PageContentChecksum: checksum,
		PageURL:             "https://telegra.ph/John-3-01-01",
	}
	db := &fakeDB{}
	store := NewTelegraphLinkStore(db)
	if err := store.SaveTelegraphLink(context.Background(), link); err != nil {
		t.Fatalf("SaveTelegraphLink: %v", err)
	}
	if !strings.Contains(db.execQuery, "INSERT INTO bible_chapter_telegraph_links") ||
		!strings.Contains(db.execQuery, "WHERE EXISTS") ||
		!strings.Contains(db.execQuery, "ON CONFLICT (translation_code, book_id, chapter_number, content_sha256)") ||
		!strings.Contains(db.execQuery, "DO NOTHING") {
		t.Fatalf("Telegraph link insert is not guarded and idempotent: %s", db.execQuery)
	}
	if len(db.execArgs) != 5 || db.execArgs[0] != "synodal" ||
		db.execArgs[1] != 43 || db.execArgs[2] != 3 ||
		db.execArgs[3] != string(checksum) || db.execArgs[4] != link.PageURL {
		t.Fatalf("unexpected insert args: %#v", db.execArgs)
	}
}

func TestTelegraphLinkStoreRejectsInvalidLinkBeforeDatabaseAccess(t *testing.T) {
	reference, _ := domain.NewChapterReference(43, 3, "synodal")
	checksum := domain.NewTelegraphContentChecksum([]byte("serialized nodes"))
	db := &fakeDB{}
	store := NewTelegraphLinkStore(db)
	link := domain.TelegraphLink{
		Reference:           reference,
		PageContentChecksum: checksum,
		PageURL:             "https://example.com/not-telegraph",
	}
	if err := store.SaveTelegraphLink(context.Background(), link); !errors.Is(err, domain.ErrInvalidTelegraphLink) {
		t.Fatalf("expected ErrInvalidTelegraphLink, got %v", err)
	}
	if db.execQuery != "" {
		t.Fatal("invalid link reached PostgreSQL")
	}
}
