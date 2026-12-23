package httpserver

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/domain"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const staffAuditWriteTimeout = 1500 * time.Millisecond

type staffAuditExec interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}

type staffAuditQueryer interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}

type staffAuditModuleReader interface {
	ListStaffAuditEvents(context.Context, identityapi.ListStaffAuditEventsCommand) (identityapi.StaffAuditPage, error)
}

// staffAuditResponseWriter records the final status and preserves optional
// interfaces used by streaming and WebSocket handlers.
type staffAuditResponseWriter struct {
	http.ResponseWriter
	status int
}

func (w *staffAuditResponseWriter) WriteHeader(statusCode int) {
	if w.status == 0 {
		w.status = statusCode
	}
	w.ResponseWriter.WriteHeader(statusCode)
}

func (w *staffAuditResponseWriter) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *staffAuditResponseWriter) statusCode() int {
	if w.status == 0 {
		return http.StatusOK
	}
	return w.status
}

func (w *staffAuditResponseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}

func (w *staffAuditResponseWriter) Flush() {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *staffAuditResponseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying response writer does not support hijacking")
	}
	return hijacker.Hijack()
}

func (w *staffAuditResponseWriter) Push(target string, options *http.PushOptions) error {
	pusher, ok := w.ResponseWriter.(http.Pusher)
	if !ok {
		return http.ErrNotSupported
	}
	return pusher.Push(target, options)
}

func (h handlers) staffAuditAttemptMiddleware(action string, next http.Handler) http.Handler {
	if next == nil {
		next = http.NotFoundHandler()
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auditWriter := &staffAuditResponseWriter{ResponseWriter: w}
		defer func() {
			var identity *domain.StaffSessionIdentity
			if value, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity); ok && value.StaffID > 0 {
				identity = &value
			}
			h.recordStaffAudit(r, identity, action, auditWriter.statusCode())
		}()
		next.ServeHTTP(auditWriter, r)
	})
}

func shouldAuditStaffRequest(r *http.Request) bool {
	if r == nil || !strings.HasPrefix(r.URL.Path, "/api/v1/staff/") {
		return false
	}
	if isUnsafeMethod(r.Method) {
		return true
	}

	path := r.URL.Path
	switch {
	case strings.HasPrefix(path, "/api/v1/staff/admin/"),
		strings.HasPrefix(path, "/api/v1/staff/students/"),
		strings.HasPrefix(path, "/api/v1/staff/course-learning/"),
		path == "/api/v1/staff/auth/me",
		path == "/api/v1/staff/auth/mfa/status",
		path == "/api/v1/staff/auth/sessions",
		strings.HasPrefix(path, "/api/v1/staff/auth/sessions/"),
		path == "/api/v1/staff/referral-link",
		strings.HasSuffix(path, "/messages"):
		return true
	default:
		// Exclude high-frequency unread/event/notification polling endpoints.
		return false
	}
}

func staffAuditActionFromRequest(r *http.Request) string {
	if r == nil {
		return "staff.unknown"
	}
	path := strings.TrimPrefix(r.URL.Path, "/api/v1/staff/")
	if path == "" {
		path = "unknown"
	}
	return strings.ToLower(r.Method) + " " + path
}

func staffAuditOutcome(statusCode int) string {
	switch {
	case statusCode == http.StatusUnauthorized,
		statusCode == http.StatusForbidden,
		statusCode == http.StatusTooManyRequests:
		return "denied"
	case statusCode >= 400:
		return "failure"
	default:
		return "success"
	}
}

// recordStaffAudit writes metadata only. Request bodies, passwords, session
// tokens, CSRF values, MFA codes and query strings are deliberately excluded.
func (h handlers) recordStaffAudit(
	r *http.Request,
	identity *domain.StaffSessionIdentity,
	action string,
	statusCode int,
) {
	if h.database == nil || r == nil {
		return
	}
	writer, ok := h.database.(staffAuditExec)
	if !ok {
		// Unit-test adapters may expose only Ping.
		return
	}
	if action == "" {
		action = staffAuditActionFromRequest(r)
	}
	action = truncateStaffAuditValue(action, 256)
	method := truncateStaffAuditValue(strings.ToUpper(r.Method), 16)
	path := truncateStaffAuditValue(r.URL.EscapedPath(), 2048)
	userAgent := truncateStaffAuditValue(normalizeStaffUserAgent(r.UserAgent()), 512)
	if statusCode < 100 || statusCode > 599 {
		statusCode = http.StatusOK
	}

	var actorID any
	if identity != nil && identity.StaffID > 0 {
		actorID = identity.StaffID
	}
	var sourceIP any
	if ip := net.ParseIP(loginClientIP(r)); ip != nil {
		sourceIP = ip.String()
	}

	ctx, cancel := context.WithTimeout(context.Background(), staffAuditWriteTimeout)
	defer cancel()

	const query = "INSERT INTO public.staff_audit_events " +
		"(actor_staff_id, action, outcome, http_method, request_path, status_code, source_ip, user_agent) " +
		"VALUES ($1, $2, $3, $4, $5, $6, $7, $8)"
	if _, err := writer.Exec(
		ctx, query, actorID, action, staffAuditOutcome(statusCode),
		method, path, statusCode, sourceIP, userAgent,
	); err != nil {
		logger := h.logger
		if logger == nil {
			logger = slog.Default()
		}
		logger.Warn("не удалось сохранить аудит действия сотрудника",
			"action", action, "status_code", statusCode, "error", err)
	}
}

func truncateStaffAuditValue(value string, maxRunes int) string {
	if maxRunes < 1 {
		return ""
	}
	runes := []rune(value)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes])
	}
	return value
}

type staffAuditEventResponse struct {
	ID           int64     `json:"id"`
	OccurredAt   time.Time `json:"occurred_at"`
	ActorStaffID *int64    `json:"actor_staff_id,omitempty"`
	Action       string    `json:"action"`
	Outcome      string    `json:"outcome"`
	Method       string    `json:"method"`
	Path         string    `json:"path"`
	StatusCode   int       `json:"status_code"`
	SourceIP     string    `json:"source_ip,omitempty"`
	UserAgent    string    `json:"user_agent,omitempty"`
}

type staffAuditEventsResponse struct {
	Events       []staffAuditEventResponse `json:"events"`
	NextBeforeID *int64                    `json:"next_before_id,omitempty"`
}

// staffListAuditEvents is administrator-only even though the outer admin
// namespace permits curators to perform read-only requests.
func (h handlers) staffListAuditEvents(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := r.Context().Value(staffSessionContextKey{}).(domain.StaffSessionIdentity)
	if !ok || identity.StaffID <= 0 {
		writeJSON(w, http.StatusUnauthorized, apiErrorResponse{Error: "unauthorized"})
		return
	}
	if !staffHasRole(identity, "administrator") {
		writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
		return
	}
	moduleReader, hasModuleReader := h.database.(staffAuditModuleReader)
	reader, hasLegacyReader := h.database.(staffAuditQueryer)
	if !hasModuleReader && !hasLegacyReader {
		writeJSON(w, http.StatusServiceUnavailable, apiErrorResponse{Error: "temporarily_unavailable"})
		return
	}

	limit := 50
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_limit"})
			return
		}
		limit = parsed
	}
	var beforeID *int64
	if raw := strings.TrimSpace(r.URL.Query().Get("before_id")); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed <= 0 {
			writeJSON(w, http.StatusBadRequest, apiErrorResponse{Error: "invalid_before_id"})
			return
		}
		beforeID = &parsed
	}

	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if hasModuleReader {
		page, err := moduleReader.ListStaffAuditEvents(ctx, identityapi.ListStaffAuditEventsCommand{
			ActorID: identity.StaffID, Limit: limit, BeforeID: beforeID,
		})
		if err != nil {
			if errors.Is(err, identityapi.ErrInvalidState) || errors.Is(err, identityapi.ErrUnauthenticated) {
				writeJSON(w, http.StatusForbidden, apiErrorResponse{Error: "insufficient_permissions"})
				return
			}
			h.writeAuditReadUnavailable(w, err)
			return
		}
		events := make([]staffAuditEventResponse, 0, len(page.Events))
		for _, event := range page.Events {
			events = append(events, staffAuditEventResponse{
				ID: event.ID, OccurredAt: event.OccurredAt, ActorStaffID: event.ActorStaffID,
				Action: event.Action, Outcome: event.Outcome, Method: event.Method,
				Path: event.Path, StatusCode: event.StatusCode,
				SourceIP: event.SourceIP, UserAgent: event.UserAgent,
			})
		}
		writeJSON(w, http.StatusOK, staffAuditEventsResponse{Events: events, NextBeforeID: page.NextBeforeID})
		return
	}
	const query = "SELECT id, occurred_at, COALESCE(actor_staff_id, 0), action, outcome, " +
		"http_method, request_path, status_code, COALESCE(host(source_ip), ''), user_agent " +
		"FROM public.staff_audit_events WHERE ($1::bigint IS NULL OR id < $1) " +
		"ORDER BY id DESC LIMIT $2"
	var beforeIDArg any
	if beforeID != nil {
		beforeIDArg = *beforeID
	}
	rows, err := reader.Query(ctx, query, beforeIDArg, limit)
	if err != nil {
		h.writeAuditReadUnavailable(w, err)
		return
	}
	defer rows.Close()

	events := make([]staffAuditEventResponse, 0, limit)
	for rows.Next() {
		var event staffAuditEventResponse
		var actorID int64
		if err := rows.Scan(
			&event.ID, &event.OccurredAt, &actorID, &event.Action, &event.Outcome,
			&event.Method, &event.Path, &event.StatusCode, &event.SourceIP, &event.UserAgent,
		); err != nil {
			h.writeAuditReadUnavailable(w, err)
			return
		}
		if actorID > 0 {
			event.ActorStaffID = &actorID
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		h.writeAuditReadUnavailable(w, err)
		return
	}

	response := staffAuditEventsResponse{Events: events}
	if len(events) > 0 {
		next := events[len(events)-1].ID
		response.NextBeforeID = &next
	}
	writeJSON(w, http.StatusOK, response)
}

func (h handlers) writeAuditReadUnavailable(w http.ResponseWriter, err error) {
	if h.logger != nil {
		h.logger.Warn("не удалось прочитать журнал аудита сотрудников", "error", err)
	}
	status := http.StatusInternalServerError
	code := "internal_error"
	if isDatabaseUnavailable(err) {
		status = http.StatusServiceUnavailable
		code = "temporarily_unavailable"
	}
	writeJSON(w, status, apiErrorResponse{Error: code})
}
