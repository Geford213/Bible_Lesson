package handlers

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/Quantum103/Tele_arch/importDOCX/internal/client"
	"github.com/Quantum103/Tele_arch/importDOCX/internal/docximport"
	"github.com/Quantum103/Tele_arch/importDOCX/internal/ratelimit"
)

const (
	maxDOCXUploadBytes       = 8 << 20
	maxDOCXMultipartOverhead = 64 << 10
	maxDOCXImportErrorRunes  = 300
	staffSessionCookieName   = "staff_session"
	staffCSRFCookieName      = "staff_csrf"
)

type Handler struct {
	auth    *client.AuthClient
	lessons *client.LessonsClient
	limiter *ratelimit.RedisLimiter
	logger  *slog.Logger
}

func New(authClient *client.AuthClient, lessonsClient *client.LessonsClient, limiter *ratelimit.RedisLimiter, logger *slog.Logger, trustedProxyCIDRs []*net.IPNet) http.Handler {
	if logger == nil {
		logger = slog.Default()
	}
	h := &Handler{auth: authClient, lessons: lessonsClient, limiter: limiter, logger: logger}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/staff/admin/import/docx/preview", h.previewDOCX)
	mux.HandleFunc("POST /api/v1/staff/admin/courses/{courseID}/import/docx", h.importDOCX)
	return securityHeaders(withTrustedProxyCIDRs(mux, trustedProxyCIDRs))
}

func (h *Handler) previewDOCX(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := h.authorizeAdministrator(w, r)
	if !ok || !h.allowAction(w, r, identity.StaffID) {
		return
	}
	document, ok := readDOCXUpload(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Text       string `json:"text"`
		Characters int    `json:"characters"`
	}{Text: document.Text, Characters: utf8.RuneCountInString(document.Text)})
}

func (h *Handler) importDOCX(w http.ResponseWriter, r *http.Request) {
	setNoStoreHeaders(w)
	identity, ok := h.authorizeAdministrator(w, r)
	if !ok || !h.allowAction(w, r, identity.StaffID) {
		return
	}
	courseID, err := strconv.ParseInt(r.PathValue("courseID"), 10, 64)
	if err != nil || courseID <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	document, ok := readDOCXUpload(w, r)
	if !ok {
		return
	}
	parsed, err := docximport.ParseLesson(document.Text)
	if err != nil {
		detail := []rune(err.Error())
		if len(detail) > maxDOCXImportErrorRunes {
			detail = detail[:maxDOCXImportErrorRunes]
		}
		writeJSON(w, http.StatusBadRequest, struct {
			Error  string `json:"error"`
			Detail string `json:"detail,omitempty"`
		}{Error: "invalid_lesson_document", Detail: string(detail)})
		return
	}

	params := client.ImportDraftLessonParams{
		Title: parsed.Title, Description: parsed.Description,
		CreatedByStaffID: identity.StaffID,
		Questions: make([]client.ImportDraftQuestion, 0, len(parsed.Questions)),
	}
	for _, imported := range parsed.Questions {
		question := client.ImportDraftQuestion{
			Number: imported.Number, Prompt: imported.Prompt, AnswerType: imported.AnswerType,
			ExpectedAnswer: imported.ExpectedAnswer, ExpectedExplanation: imported.ExpectedExplanation,
			Note: imported.Note, Options: make([]client.ImportDraftOption, 0, len(imported.Options)),
			BiblePassages: make([]client.BiblePassage, 0, len(imported.BiblePassages)),
		}
		for _, option := range imported.Options {
			question.Options = append(question.Options, client.ImportDraftOption{Text: option.Text, IsCorrect: option.IsCorrect})
		}
		for _, passage := range imported.BiblePassages {
			question.BiblePassages = append(question.BiblePassages, client.BiblePassage{
				BookName: passage.BookName, Chapter: passage.Chapter,
				StartVerse: passage.StartVerse, EndVerse: passage.EndVerse,
				PassageText: passage.PassageText,
			})
		}
		params.Questions = append(params.Questions, question)
	}

	lesson, err := h.lessons.ImportDraftLesson(r.Context(), courseID, params)
	if err != nil {
		var upstream *client.LessonsResponseError
		if errors.As(err, &upstream) {
			if len(upstream.Body) > 0 && json.Valid(upstream.Body) {
				writeRawJSON(w, upstream.StatusCode, upstream.Body)
			} else {
				writeError(w, upstream.StatusCode, "lessons_service_rejected_import")
			}
			return
		}
		h.logger.Error("Lessons Service draft import failed", "error", err)
		writeError(w, http.StatusServiceUnavailable, "lessons_service_unavailable")
		return
	}
	writeRawJSON(w, http.StatusCreated, lesson)
}

func (h *Handler) authorizeAdministrator(w http.ResponseWriter, r *http.Request) (client.StaffIdentity, bool) {
	cookie, err := r.Cookie(staffSessionCookieName)
	if err != nil || cookie.Value == "" {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return client.StaffIdentity{}, false
	}
	csrfHeader, csrfCookie, csrfOK := requestCSRFCredentials(r)
	if !csrfOK {
		// Validate the opaque session first to preserve the established 401/403
		// behavior; no browser cookies other than the CSRF proof are forwarded.
		csrfHeader, csrfCookie = "", ""
	}
	identity, status, err := h.auth.ValidateSession(r.Context(), cookie.Value, csrfHeader, csrfCookie)
	if err != nil {
		if status == http.StatusUnauthorized {
			writeError(w, http.StatusUnauthorized, "unauthorized")
		} else if status == http.StatusForbidden {
			writeError(w, http.StatusForbidden, "csrf_token_invalid")
		} else {
			h.logger.Error("Auth Service session validation failed", "status", status, "error", err)
			writeError(w, http.StatusServiceUnavailable, "authentication_service_unavailable")
		}
		return client.StaffIdentity{}, false
	}
	if identity.StaffID <= 0 || strings.TrimSpace(identity.Email) == "" ||
		identity.ExpiresAt.IsZero() || !identity.ExpiresAt.After(time.Now()) {
		writeError(w, http.StatusUnauthorized, "unauthorized")
		return client.StaffIdentity{}, false
	}
	if !identity.MFAAuthenticated {
		writeError(w, http.StatusForbidden, "mfa_session_required")
		return client.StaffIdentity{}, false
	}
	if !sameOrigin(r) {
		writeError(w, http.StatusForbidden, "origin_not_allowed")
		return client.StaffIdentity{}, false
	}
	if !csrfOK {
		writeError(w, http.StatusForbidden, "csrf_token_invalid")
		return client.StaffIdentity{}, false
	}
	if identity.MustChangePassword {
		writeError(w, http.StatusForbidden, "password_change_required")
		return client.StaffIdentity{}, false
	}
	administrator := false
	for _, role := range identity.Roles {
		if role == "administrator" {
			administrator = true
			break
		}
	}
	if !administrator {
		writeError(w, http.StatusForbidden, "insufficient_permissions")
		return client.StaffIdentity{}, false
	}
	return identity, true
}

func (h *Handler) allowAction(w http.ResponseWriter, r *http.Request, staffID int64) bool {
	retryAfter, err := h.limiter.Allow(r.Context(), staffID)
	if err != nil {
		h.logger.Error("staff content-write rate limiter unavailable", "error", err)
		writeError(w, http.StatusServiceUnavailable, "temporarily_unavailable")
		return false
	}
	if retryAfter > 0 {
		w.Header().Set("Retry-After", ratelimit.RetryAfterHeader(retryAfter))
		writeError(w, http.StatusTooManyRequests, "rate_limited")
		return false
	}
	return true
}

func readDOCXUpload(w http.ResponseWriter, r *http.Request) (docximport.Document, bool) {
	mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
		writeError(w, http.StatusUnsupportedMediaType, "content_type_must_be_multipart")
		return docximport.Document{}, false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxDOCXUploadBytes+maxDOCXMultipartOverhead)
	reader, err := r.MultipartReader()
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart")
		return docximport.Document{}, false
	}
	part, err := reader.NextRawPart()
	if err != nil {
		writeUploadError(w, err)
		return docximport.Document{}, false
	}
	if part.FormName() != "document" || part.FileName() == "" ||
		!strings.EqualFold(filepath.Ext(part.FileName()), ".docx") {
		_ = part.Close()
		writeError(w, http.StatusBadRequest, "docx_file_required")
		return docximport.Document{}, false
	}
	if strings.TrimSpace(part.Header.Get("Content-Transfer-Encoding")) != "" {
		_ = part.Close()
		writeError(w, http.StatusBadRequest, "unsupported_file_transfer_encoding")
		return docximport.Document{}, false
	}
	document, parseErr := docximport.Parse(part)
	closeErr := part.Close()
	if closeErr != nil {
		writeUploadError(w, closeErr)
		return docximport.Document{}, false
	}
	if parseErr != nil {
		if errors.Is(parseErr, docximport.ErrTooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "file_too_large")
		} else {
			writeError(w, http.StatusBadRequest, "invalid_docx")
		}
		return docximport.Document{}, false
	}
	if _, err := reader.NextRawPart(); err != io.EOF {
		if err != nil {
			writeUploadError(w, err)
		} else {
			writeError(w, http.StatusBadRequest, "exactly_one_file_required")
		}
		return docximport.Document{}, false
	}
	return document, true
}

func writeUploadError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, "request_too_large")
		return
	}
	writeError(w, http.StatusBadRequest, "invalid_multipart")
}

// withTrustedProxyCIDRs prevents direct callers from spoofing the forwarded
// scheme used by Origin validation. Gateway overwrites X-Forwarded-Proto.
func withTrustedProxyCIDRs(next http.Handler, cidrs []*net.IPNet) http.Handler {
	if len(cidrs) == 0 {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		trusted := false
		for _, cidr := range cidrs {
			if ip != nil && cidr.Contains(ip) {
				trusted = true
				break
			}
		}
		request := r.Clone(r.Context())
		values := request.Header.Values("X-Forwarded-Proto")
		if !trusted || len(values) != 1 {
			request.Header.Set("X-Forwarded-Proto", "untrusted")
		} else {
			value := strings.ToLower(strings.TrimSpace(values[0]))
			if value != "http" && value != "https" {
				request.Header.Set("X-Forwarded-Proto", "untrusted")
			} else {
				request.Header.Set("X-Forwarded-Proto", value)
			}
		}
		next.ServeHTTP(w, request)
	})
}

// requestCSRFCredentials accepts one matching header/cookie pair. Auth Service
// validates the pair against the CSRF digest stored with the opaque session;
// the digest itself is never returned across the service boundary.
func requestCSRFCredentials(r *http.Request) (string, string, bool) {
	headers := r.Header.Values("X-CSRF-Token")
	if len(headers) != 1 || headers[0] == "" || len(headers[0]) > 128 {
		return "", "", false
	}
	var csrfCookie string
	cookieCount := 0
	for _, cookie := range r.Cookies() {
		if cookie.Name == staffCSRFCookieName {
			cookieCount++
			csrfCookie = cookie.Value
		}
	}
	if cookieCount != 1 || csrfCookie == "" || len(csrfCookie) > 128 ||
		subtle.ConstantTimeCompare([]byte(headers[0]), []byte(csrfCookie)) != 1 {
		return "", "", false
	}
	return headers[0], csrfCookie, true
}

// sameOrigin requires one well-formed Origin with the same scheme and
// authority. Gateway overwrites X-Forwarded-Proto for proxied requests.
func sameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) != 1 {
		return false
	}
	raw := origins[0]
	if raw == "" || strings.TrimSpace(raw) != raw || strings.ContainsAny(raw, "?#") {
		return false
	}
	origin, err := url.Parse(raw)
	if err != nil || origin.Scheme == "" || origin.Host == "" ||
		origin.User != nil || origin.Path != "" || origin.RawQuery != "" ||
		origin.Fragment != "" || origin.Opaque != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	} else if values := r.Header.Values("X-Forwarded-Proto"); len(values) == 1 {
		switch strings.ToLower(strings.TrimSpace(values[0])) {
		case "http", "https":
			scheme = strings.ToLower(strings.TrimSpace(values[0]))
		default:
			return false
		}
	} else if len(values) > 1 {
		return false
	}
	if !strings.EqualFold(origin.Scheme, scheme) {
		return false
	}
	originHost, originPort, ok := normalizedAuthority(origin.Host, scheme)
	if !ok {
		return false
	}
	requestHost, requestPort, ok := normalizedAuthority(r.Host, scheme)
	return ok && strings.EqualFold(originHost, requestHost) && originPort == requestPort
}

func normalizedAuthority(authority, scheme string) (string, int, bool) {
	if authority == "" || strings.ContainsAny(authority, " \t\r\n") || strings.HasSuffix(authority, ":") {
		return "", 0, false
	}
	parsed, err := url.Parse("//" + authority)
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return "", 0, false
	}
	host := strings.ToLower(parsed.Hostname())
	if host == "" || strings.ContainsAny(host, "%/\\,") {
		return "", 0, false
	}
	port := 0
	rawPort := parsed.Port()
	if rawPort == "" {
		if scheme == "https" {
			port = 443
		} else if scheme == "http" {
			port = 80
		} else {
			return "", 0, false
		}
	} else {
		for _, digit := range rawPort {
			if digit < '0' || digit > '9' {
				return "", 0, false
			}
		}
		parsedPort, parseErr := strconv.Atoi(rawPort)
		if parseErr != nil || parsedPort < 1 || parsedPort > 65535 {
			return "", 0, false
		}
		port = parsedPort
	}
	return host, port, true
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		next.ServeHTTP(w, r)
	})
}

func setNoStoreHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
}

func writeError(w http.ResponseWriter, status int, code string) {
	writeJSON(w, status, map[string]string{"error": code})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeRawJSON(w http.ResponseWriter, status int, body []byte) {
	if !json.Valid(body) {
		writeError(w, http.StatusBadGateway, "invalid_service_response")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

