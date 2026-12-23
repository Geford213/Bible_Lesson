package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/modules/contentcatalog/domain"
	"github.com/jackc/pgx/v5"
)

func (r *CatalogRepository) CreateDraftCourse(ctx context.Context, params domain.CreateCourseParams) (domain.Course, error) {
	params.Slug = strings.TrimSpace(params.Slug)
	params.Title = strings.TrimSpace(params.Title)
	if (params.Slug != "" && (!validCourseSlug(params.Slug) || len(params.Slug) > 100)) ||
		params.Title == "" || len(params.Title) > 200 ||
		params.CreatedByStaffID < 0 ||
		(params.Description != nil && len(*params.Description) > 4000) {
		return domain.Course{}, ErrInvalidInput
	}
	var description any
	if params.Description != nil && strings.TrimSpace(*params.Description) != "" {
		description = strings.TrimSpace(*params.Description)
	}

	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.Course{}, mapDatabaseError("начать транзакцию создания курса", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if params.CategoryID <= 0 {
		err = tx.QueryRow(ctx, "SELECT id FROM course_categories WHERE is_default = TRUE").Scan(&params.CategoryID)
	} else {
		err = tx.QueryRow(ctx, "SELECT id FROM course_categories WHERE id = $1", params.CategoryID).Scan(&params.CategoryID)
	}
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.Course{}, ErrNotFound
		}
		return domain.Course{}, mapDatabaseError("проверить категорию нового курса", err)
	}

	baseSlug := params.Slug
	if baseSlug == "" {
		baseSlug = courseSlugFromTitle(params.Title)
	}
	var course domain.Course
	created := false
	for suffix := 1; suffix <= 1000; suffix++ {
		slug := baseSlug
		if suffix > 1 {
			slug = fmt.Sprintf("%s-%d", baseSlug, suffix)
		}
		course, err = scanCourse(tx.QueryRow(ctx, `
			INSERT INTO courses (category_id, slug, title, description, status, created_by_staff_id)
			VALUES ($1, $2, $3, $4, 'draft', NULLIF($5, 0))
			ON CONFLICT (slug) DO NOTHING
			RETURNING id, slug, title, description, status, published_at,
			          created_at, updated_at, 0::INTEGER, category_id,
			          (SELECT title FROM course_categories WHERE id = category_id)
		`, params.CategoryID, slug, params.Title, description, params.CreatedByStaffID))
		if err == nil {
			created = true
			break
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return domain.Course{}, mapDatabaseError("создать черновик курса", err)
		}
	}
	if !created {
		return domain.Course{}, ErrConflict
	}

	if params.CreatedByStaffID > 0 {
		if _, err := tx.Exec(ctx, `
			INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
			VALUES ($1, 'course.draft.create', 'course', $2,
			        jsonb_build_object('slug', $3::text, 'status', 'draft', 'category_id', $4::bigint))
		`, params.CreatedByStaffID, course.ID, course.Slug, params.CategoryID); err != nil {
			return domain.Course{}, mapDatabaseError("записать аудит создания курса", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.Course{}, mapDatabaseError("зафиксировать создание черновика курса", err)
	}
	return course, nil
}

// courseSlugFromTitle creates an internal URL-safe identifier; authors never need to enter it.
func courseSlugFromTitle(title string) string {
	var result strings.Builder
	pendingDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(title)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			if pendingDash && result.Len() > 0 {
				result.WriteByte('-')
			}
			result.WriteRune(r)
			pendingDash = false
		} else {
			pendingDash = true
		}
	}
	base := strings.Trim(result.String(), "-")
	if base == "" {
		return "course"
	}
	if len(base) > 80 {
		base = strings.TrimRight(base[:80], "-")
	}
	return base
}

func validCourseSlug(slug string) bool {
	if slug == "" || strings.HasPrefix(slug, "-") || strings.HasSuffix(slug, "-") {
		return false
	}
	previousHyphen := false
	for _, char := range slug {
		isLetter := char >= 'a' && char <= 'z'
		isDigit := char >= '0' && char <= '9'
		if char == '-' {
			if previousHyphen {
				return false
			}
			previousHyphen = true
			continue
		}
		if !isLetter && !isDigit {
			return false
		}
		previousHyphen = false
	}
	return true
}

// ListCourseCategoriesForStaff includes categories with no courses so content can be prepared ahead of publication.
func (r *CatalogRepository) ListCourseCategoriesForStaff(ctx context.Context) ([]domain.CourseCategory, error) {
	const query = `
		SELECT cc.id, cc.title, cc.sort_order, count(c.id)::INTEGER
		FROM course_categories cc
		LEFT JOIN courses c ON c.category_id = cc.id
		GROUP BY cc.id, cc.title, cc.sort_order
		ORDER BY cc.sort_order, cc.title, cc.id
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, mapDatabaseError("получить категории для администратора", err)
	}
	defer rows.Close()
	categories := make([]domain.CourseCategory, 0)
	for rows.Next() {
		var category domain.CourseCategory
		if err := rows.Scan(&category.ID, &category.Title, &category.SortOrder, &category.CourseCount); err != nil {
			return nil, mapDatabaseError("прочитать категорию для администратора", err)
		}
		categories = append(categories, category)
	}
	if err := rows.Err(); err != nil {
		return nil, mapDatabaseError("обойти категории для администратора", err)
	}
	return categories, nil
}

func (r *CatalogRepository) CreateCourseCategory(ctx context.Context, title string, createdByStaffID int64) (domain.CourseCategory, error) {
	title = strings.TrimSpace(title)
	if title == "" || len(title) > 120 || createdByStaffID <= 0 {
		return domain.CourseCategory{}, ErrInvalidInput
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return domain.CourseCategory{}, mapDatabaseError("начать создание категории", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var category domain.CourseCategory
	err = tx.QueryRow(ctx, `
		INSERT INTO course_categories (title, sort_order)
		VALUES ($1, (SELECT COALESCE(MAX(sort_order), 0) + 1 FROM course_categories))
		RETURNING id, title, sort_order, 0::INTEGER
	`, title).Scan(&category.ID, &category.Title, &category.SortOrder, &category.CourseCount)
	if err != nil {
		return domain.CourseCategory{}, mapDatabaseError("создать категорию курсов", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO audit_events (actor_staff_id, action, entity_type, entity_id, details)
		VALUES ($1, 'course_category.create', 'course_category', $2,
		        jsonb_build_object('title', $3::text))
	`, createdByStaffID, category.ID, category.Title); err != nil {
		return domain.CourseCategory{}, mapDatabaseError("записать аудит создания категории", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return domain.CourseCategory{}, mapDatabaseError("зафиксировать создание категории", err)
	}
	return category, nil
}
