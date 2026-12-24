package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
)

type miniAppIdentityScopeCabinet struct {
	studentIDs []int64
}

func (c *miniAppIdentityScopeCabinet) GetStudentCabinet(_ context.Context, studentID int64) (domain.StudentCabinet, error) {
	c.studentIDs = append(c.studentIDs, studentID)
	if studentID != 42 {
		return domain.StudentCabinet{}, domain.ErrNotFound
	}
	return domain.StudentCabinet{
		RegisteredAt: time.Date(2026, time.January, 2, 0, 0, 0, 0, time.UTC),
		Courses: []domain.StudentCabinetCourse{{
			CourseID: 420, Title: "Личный курс ученика A", Mode: "ai", Status: "in_progress",
		}},
	}, nil
}

type miniAppIdentityScopeLearning struct {
	MiniAppLearningAPI
	studentIDs []int64
}

func (l *miniAppIdentityScopeLearning) ActiveCourse(_ context.Context, studentID int64) (domain.CourseEnrollmentProgress, error) {
	l.studentIDs = append(l.studentIDs, studentID)
	return domain.CourseEnrollmentProgress{}, domain.ErrNotFound
}

type miniAppIdentityScopeStudents struct{}

func (miniAppIdentityScopeStudents) EnsureByTelegramID(_ context.Context, params identityapi.EnsureStudentCommand) (identityapi.StudentIdentity, error) {
	return identityapi.StudentIdentity{ID: 42, TelegramID: params.TelegramID, DisplayName: params.DisplayName, AccountStatus: "active"}, nil
}

func (miniAppIdentityScopeStudents) EnsureCuratorAssigned(context.Context, int64) error {
	return nil
}

func (miniAppIdentityScopeStudents) GetByTelegramID(_ context.Context, telegramID int64) (identityapi.StudentIdentity, error) {
	return identityapi.StudentIdentity{ID: 42, TelegramID: telegramID, DisplayName: "Student A", AccountStatus: "active"}, nil
}

func TestMiniAppBootstrapUsesAuthenticatedStudentInsteadOfCallerSuppliedID(t *testing.T) {
	const botToken = "miniapp-student-isolation-test-token"
	now := time.Now().UTC()
	initData := makeMiniAppInitData(botToken, `{"id":1234567,"first_name":"Student A"}`, now)
	user, err := validateTelegramWebAppInitData(initData, botToken, now)
	if err != nil {
		t.Fatalf("validate Telegram initData: %v", err)
	}

	sessions := &fakeMiniAppSessionStore{}
	token, _, err := sessions.CreateFromInitData(context.Background(), user, initData)
	if err != nil {
		t.Fatalf("create authenticated Mini App session: %v", err)
	}
	cabinet := &miniAppIdentityScopeCabinet{}
	learning := &miniAppIdentityScopeLearning{}
	handler := NewHandlerWithTelegramMiniApp(nil, MiniAppDependencies{
		BotToken: botToken, Students: miniAppIdentityScopeStudents{},
		Cabinet: cabinet, Catalog: fakeCatalogAPI{courses: []domain.Course{}},
		Learning: learning, Sessions: sessions,
	})

	// The query attempts to select student B, but the signed Telegram session
	// belongs to student A and is the only source of the student identity.
	request := httptest.NewRequest(http.MethodGet,
		"https://mini.example.test/api/v1/miniapp/bootstrap?student_id=84&telegram_id=2222222", nil)
	request.AddCookie(&http.Cookie{Name: miniAppSessionCookieName, Value: token})
	request.Header.Set(miniAppInitDataHeader, initData)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("bootstrap status = %d, want %d; body=%s", response.Code, http.StatusOK, response.Body.String())
	}
	if len(cabinet.studentIDs) != 1 || cabinet.studentIDs[0] != 42 {
		t.Fatalf("cabinet was queried for caller-selected identity: student IDs=%v, want [42]", cabinet.studentIDs)
	}
	if len(learning.studentIDs) != 1 || learning.studentIDs[0] != 42 {
		t.Fatalf("active course was queried for caller-selected identity: student IDs=%v, want [42]", learning.studentIDs)
	}

	var body miniAppBootstrapResponse
	if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode bootstrap response: %v", err)
	}
	if body.Student.DisplayName != "Student A" || len(body.Cabinet.Courses) != 1 ||
		body.Cabinet.Courses[0].CourseID != 420 || body.Cabinet.Courses[0].Title != "Личный курс ученика A" {
		t.Fatalf("bootstrap returned unexpected student data: %+v", body)
	}
}
