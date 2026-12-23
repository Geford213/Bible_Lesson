package ports

// BibleChapterReference is the stable reference data required by the existing
// publication workflow to enqueue a supported full-chapter fetch.
type BibleChapterReference struct {
	TranslationCode string
	BookID          int
}

// BibleChapterReferenceResolver isolates Content & Catalog from Scripture's
// book-name and translation lookup implementation. It is intentionally a
// pure lookup port so publication can keep outbox writes in its DB transaction.
type BibleChapterReferenceResolver interface {
	ResolveBibleChapter(bookName, translationName string) (BibleChapterReference, bool)
}
