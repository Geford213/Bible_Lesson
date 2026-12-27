package models

// ChapterReference identifies a Bible chapter in the canonical book order.
type ChapterReference struct {
	BookID int
	BookName string
	Chapter int
	Translation string
}
