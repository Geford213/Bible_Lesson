package handlers

import (
	"bufio"
	"bytes"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func testUpstreams() Upstreams {
	return Upstreams{
		Auth:       "http://127.0.0.1:18081",
		User:       "http://127.0.0.1:18082",
		Lessons:    "http://127.0.0.1:18083",
		ImportDOCX: "http://127.0.0.1:18084",
	}
}

func TestRouteInventoryHasAnOwner(t *testing.T) {
	proxy, err := NewProxy(testUpstreams(), "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		path    string
		service string
	}{
		{"/api/v1/staff/auth/login", "auth-service"},
		{"/api/v1/staff/auth/mfa/verify", "auth-service"},
		{"/api/v1/staff/auth/me", "auth-service"},
		{"/api/v1/staff/auth/password", "auth-service"},
		{"/api/v1/staff/auth/mfa/status", "auth-service"},
		{"/api/v1/staff/auth/mfa/device/rotation/start", "auth-service"},
		{"/api/v1/staff/auth/mfa/device/rotation/complete", "auth-service"},
		{"/api/v1/staff/auth/mfa/device/rotation/cancel", "auth-service"},
		{"/api/v1/staff/auth/mfa/recovery-codes/rotate", "auth-service"},
		{"/api/v1/staff/auth/sessions", "auth-service"},
		{"/api/v1/staff/auth/sessions/91", "auth-service"},
		{"/api/v1/staff/auth/sessions/revoke-others", "auth-service"},
		{"/api/v1/staff/auth/logout", "auth-service"},
		{"/api/v1/miniapp/auth/session", "auth-service"},
		{"/api/v1/miniapp/auth/logout", "auth-service"},

		{"/api/v1/staff/admin/staff", "user-service"},
		{"/api/v1/staff/admin/staff/7/roles", "user-service"},
		{"/api/v1/staff/admin/staff/7/roles/curator", "user-service"},
		{"/api/v1/staff/admin/staff/7/status", "user-service"},
		{"/api/v1/staff/admin/staff/7/reset-password", "user-service"},
		{"/api/v1/staff/admin/staff/7/reset-mfa", "user-service"},
		{"/api/v1/staff/admin/students", "user-service"},
		{"/api/v1/staff/admin/students/9/curator", "user-service"},
		{"/api/v1/staff/admin/audit-events", "user-service"},
		{"/api/v1/staff/students/9/conversation", "user-service"},
		{"/api/v1/staff/students/9/label", "user-service"},
		{"/api/v1/staff/conversations", "user-service"},
		{"/api/v1/staff/conversations/unread", "user-service"},
		{"/api/v1/staff/conversations/events", "user-service"},
		{"/api/v1/staff/conversations/33/messages", "user-service"},
		{"/api/v1/staff/conversations/33/read", "user-service"},
		{"/api/v1/staff/telegram/status", "user-service"},
		{"/api/v1/staff/telegram/notifications", "user-service"},
		{"/api/v1/staff/telegram/preferences", "user-service"},
		{"/api/v1/staff/telegram/link-token", "user-service"},
		{"/api/v1/staff/referral-link", "user-service"},
		{"/api/v1/staff/referral-link/lesson", "user-service"},
		{"/api/v1/miniapp/registration", "user-service"},
		{"/api/v1/miniapp/privacy/export", "user-service"},
		{"/api/v1/miniapp/privacy/data", "user-service"},
		{"/api/v1/miniapp/conversation", "user-service"},
		{"/api/v1/miniapp/conversation/read", "user-service"},
		{"/api/v1/miniapp/conversation/unread", "user-service"},
		{"/api/v1/miniapp/conversation/messages", "user-service"},

		{"/api/v1/courses", "lessons"},
		{"/api/v1/courses/4", "lessons"},
		{"/api/v1/courses/4/lessons", "lessons"},
		{"/api/v1/courses/4/lessons/5", "lessons"},
		{"/api/v1/lessons/5", "lessons"},
		{"/api/v1/staff/course-learning/review-queue", "lessons"},
		{"/api/v1/staff/course-learning/students", "lessons"},
		{"/api/v1/staff/course-learning/students/9/courses/10/lessons", "lessons"},
		{"/api/v1/staff/course-learning/students/9/courses/10/lessons/11/answers", "lessons"},
		{"/api/v1/staff/course-learning/students/9/courses/10/lessons/11/approve", "lessons"},
		{"/api/v1/staff/course-learning/attempts/12/review", "lessons"},
		{"/api/v1/staff/admin/dashboard/statistics", "lessons"},
		{"/api/v1/staff/admin/course-categories", "lessons"},
		{"/api/v1/staff/admin/courses", "lessons"},
		{"/api/v1/staff/admin/courses/4/lessons", "lessons"},
		{"/api/v1/staff/admin/courses/4/publish", "lessons"},
		{"/api/v1/staff/admin/lessons/5/revisions", "lessons"},
		{"/api/v1/staff/admin/lesson-versions/6", "lessons"},
		{"/api/v1/staff/admin/lesson-versions/6/questions", "lessons"},
		{"/api/v1/staff/admin/lesson-versions/6/questions/7", "lessons"},
		{"/api/v1/staff/admin/lesson-versions/6/publish", "lessons"},
		{"/api/v1/staff/courses", "lessons"},
		{"/api/v1/staff/courses/4/lessons", "lessons"},
		{"/api/v1/miniapp/bootstrap", "lessons"},
		{"/api/v1/miniapp/courses/4", "lessons"},
		{"/api/v1/miniapp/courses/4/start", "lessons"},
		{"/api/v1/miniapp/course-runs/8/lessons", "lessons"},
		{"/api/v1/miniapp/course-runs/8/lessons/4/start", "lessons"},
		{"/api/v1/miniapp/lesson-enrollments/3/questions/4", "lessons"},
		{"/api/v1/miniapp/lesson-enrollments/3/questions/4/answer", "lessons"},
		{"/api/v1/miniapp/lesson-enrollments/3/questions/navigate", "lessons"},
		{"/api/v1/miniapp/lesson-enrollments/3/complete", "lessons"},

		{"/api/v1/staff/admin/import/docx/preview", "importdocx"},
		{"/api/v1/staff/admin/courses/4/import/docx", "importdocx"},
		{"/api/v1/staff/admin/courses/4/import/docx/jobs/2", "importdocx"},
	}
	for _, tc := range cases {
		tc := tc
		t.Run(tc.path, func(t *testing.T) {
			got := proxy.findRoute(tc.path)
			if got == nil {
				t.Fatalf("no route matched %s", tc.path)
			}
			if got.service != tc.service {
				t.Fatalf("route %s went to %s, want %s", tc.path, got.service, tc.service)
			}
		})
	}
}

func TestRouteMatchingUsesLongestMatchAndPathBoundaries(t *testing.T) {
	proxy, err := NewProxy(testUpstreams(), "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		path    string
		service string
	}{
		{"/api/v1/staff/admin/courses/42/import/docx", "importdocx"},
		{"/api/v1/staff/admin/courses/42/import/docx/preview", "importdocx"},
		{"/api/v1/staff/admin/courses/42/lessons", "lessons"},
		{"/api/v1/staff/admin/staff/42/roles", "user-service"},
		{"/api/v1/staff/telegram/status", "user-service"},
		{"/api/v1/staff/telegramish/status", ""},
		{"/api/v1/staff/admin/staffing", ""},
		{"/api/v1/staff/admin/courses-extra", ""},
	}
	for _, tc := range tests {
		got := proxy.findRoute(tc.path)
		if tc.service == "" {
			if got != nil {
				t.Errorf("%s unexpectedly matched %s", tc.path, got.service)
			}
			continue
		}
		if got == nil || got.service != tc.service {
			t.Errorf("%s matched %v, want %s", tc.path, got, tc.service)
		}
	}
}

func TestProxyPreservesRequestAndResponseAndOverwritesInternalToken(t *testing.T) {
	type observed struct {
		method, requestURI, body, cookie, token, customHeader string
	}
	observedRequests := make(chan observed, 1)
	user := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		observedRequests <- observed{
			method: r.Method, requestURI: r.URL.RequestURI(), body: string(body),
			cookie: r.Header.Get("Cookie"),
			token: r.Header.Get("X-Internal-Service-Token"),
			customHeader: r.Header.Get("X-Client-Header"),
		}
		w.Header().Set("Content-Type", "application/vnd.example+json")
		w.Header().Set("X-Upstream-Header", "kept")
		w.Header().Add("Set-Cookie", "staff_session=opaque; Path=/api/v1/staff/; HttpOnly")
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "upstream-body")
	}))
	defer user.Close()

	upstreams := testUpstreams()
	upstreams.User = user.URL
	upstreams.Auth, upstreams.Lessons, upstreams.ImportDOCX = user.URL, user.URL, user.URL
	proxy, err := NewProxy(upstreams, "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(proxy)
	defer gateway.Close()

	req, err := http.NewRequest(http.MethodPatch,
		gateway.URL+"/api/v1/staff/admin/staff/42/status?source=panel&active=false",
		strings.NewReader("request-body"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", "staff_session=opaque; staff_csrf=csrf")
	req.Header.Set("X-Internal-Service-Token", "attacker-value")
	req.Header.Set("X-Client-Header", "must-survive")
	response, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	responseBody, _ := io.ReadAll(response.Body)
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusAccepted)
	}
	if string(responseBody) != "upstream-body" {
		t.Fatalf("response body = %q", responseBody)
	}
	if response.Header.Get("Content-Type") != "application/vnd.example+json" ||
		response.Header.Get("X-Upstream-Header") != "kept" {
		t.Fatalf("upstream response headers were not preserved: %v", response.Header)
	}
	if !strings.Contains(strings.Join(response.Header.Values("Set-Cookie"), "\n"), "staff_session=opaque") {
		t.Fatalf("Set-Cookie was not preserved: %v", response.Header.Values("Set-Cookie"))
	}

	got := <-observedRequests
	if got.method != http.MethodPatch ||
		got.requestURI != "/api/v1/staff/admin/staff/42/status?source=panel&active=false" ||
		got.body != "request-body" ||
		got.cookie != "staff_session=opaque; staff_csrf=csrf" ||
		got.token != "gateway-secret" ||
		got.customHeader != "must-survive" {
		t.Fatalf("request contract was not preserved: %+v", got)
	}
}

func TestInternalNamespaceIsNotPublic(t *testing.T) {
	proxy, err := NewProxy(testUpstreams(), "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{
		"/internal/v1/auth/session/validate",
		"/internal/",
		"/internal",
	} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPost, path, nil)
		proxy.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusNotFound {
			t.Errorf("%s status = %d, want 404", path, recorder.Code)
		}
	}
}

func TestReverseProxyFlushesStreamingResponses(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.WriteHeader(http.StatusOK)
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("upstream writer does not support Flusher")
			return
		}
		_, _ = io.WriteString(w, "data: ready\n\n")
		flusher.Flush()
		<-r.Context().Done()
	}))
	defer upstream.Close()

	upstreams := testUpstreams()
	upstreams.User = upstream.URL
	upstreams.Auth, upstreams.Lessons, upstreams.ImportDOCX = upstream.URL, upstream.URL, upstream.URL
	proxy, err := NewProxy(upstreams, "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(proxy)
	defer gateway.Close()

	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(gateway.URL + "/api/v1/staff/conversations/events")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	line, err := bufio.NewReader(response.Body).ReadString('\n')
	if err != nil {
		t.Fatalf("stream did not flush first event: %v", err)
	}
	if line != "data: ready\n" {
		t.Fatalf("first event line = %q", line)
	}
}

func TestReverseProxySupportsWebSocketUpgrade(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			t.Errorf("upstream Upgrade header = %q", r.Header.Get("Upgrade"))
			http.Error(w, "upgrade required", http.StatusBadRequest)
			return
		}
		hijacker, ok := w.(http.Hijacker)
		if !ok {
			t.Error("upstream writer does not support Hijacker")
			return
		}
		conn, rw, err := hijacker.Hijack()
		if err != nil {
			t.Errorf("hijack upstream connection: %v", err)
			return
		}
		defer conn.Close()
		key := r.Header.Get("Sec-WebSocket-Key")
		accept := websocketAccept(key)
		_, _ = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", accept)
		_ = rw.Flush()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		_, _ = io.Copy(io.Discard, conn)
	}))
	defer upstream.Close()

	upstreams := testUpstreams()
	upstreams.User = upstream.URL
	upstreams.Auth, upstreams.Lessons, upstreams.ImportDOCX = upstream.URL, upstream.URL, upstream.URL
	proxy, err := NewProxy(upstreams, "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(proxy)
	defer gateway.Close()

	gatewayURL, err := url.Parse(gateway.URL)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", gatewayURL.Host, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	key := base64.StdEncoding.EncodeToString([]byte("0123456789abcdef"))
	_, err = fmt.Fprintf(conn,
		"GET /api/v1/staff/conversations/events HTTP/1.1\r\nHost: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n",
		gatewayURL.Host, key)
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	response, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodGet})
	if err != nil {
		t.Fatalf("read WebSocket handshake: %v", err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("WebSocket status = %d, want 101", response.StatusCode)
	}
	if response.Header.Get("Sec-WebSocket-Accept") != websocketAccept(key) {
		t.Fatalf("WebSocket accept header was not forwarded: %v", response.Header)
	}
}

func websocketAccept(key string) string {
	const websocketGUID = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	sum := sha1.Sum([]byte(key + websocketGUID))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func TestReverseProxyTrustsForwardedHeadersOnlyFromConfiguredPeer(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Forwarded-Proto"); got != "https" {
			t.Errorf("X-Forwarded-Proto = %q, want https", got)
		}
		if got := r.Header.Get("X-Forwarded-For"); got != "203.0.113.7" {
			t.Errorf("X-Forwarded-For = %q, want 203.0.113.7", got)
		}
		if got := r.Header.Get("X-Forwarded-Host"); got != "learning.example" {
			t.Errorf("X-Forwarded-Host = %q, want learning.example", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, trusted, err := net.ParseCIDR("10.30.0.10/32")
	if err != nil {
		t.Fatal(err)
	}
	proxy := newReverseProxy(target, "gateway-secret", trusted)
	request := httptest.NewRequest(http.MethodGet, "http://learning.example/api/v1/courses", nil)
	request.RemoteAddr = "10.30.0.10:43122"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Forwarded-For", "203.0.113.7")
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
}

func TestReverseProxyRejectsSpoofedForwardedHeadersFromUntrustedPeer(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("X-Forwarded-Proto"); got != "http" {
			t.Errorf("X-Forwarded-Proto = %q, want http", got)
		}
		if got := r.Header.Get("X-Forwarded-For"); got != "192.0.2.44" {
			t.Errorf("X-Forwarded-For = %q, want 192.0.2.44", got)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, trusted, err := net.ParseCIDR("10.30.0.10/32")
	if err != nil {
		t.Fatal(err)
	}
	proxy := newReverseProxy(target, "gateway-secret", trusted)
	request := httptest.NewRequest(http.MethodGet, "http://learning.example/api/v1/courses", nil)
	request.RemoteAddr = "192.0.2.44:43122"
	request.Header.Set("X-Forwarded-Proto", "https")
	request.Header.Set("X-Forwarded-For", "203.0.113.7")
	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
}


func TestCourseDOCXUploadPassesMultipartUnmodified(t *testing.T) {
	type observed struct {
		method, requestURI, contentType, cookie, csrf, trace string
		body                                                []byte
		contentLength                                       int64
	}
	observedRequests := make(chan observed, 1)
	importDOCX := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read request body", http.StatusBadRequest)
			return
		}
		observedRequests <- observed{
			method: r.Method, requestURI: r.URL.RequestURI(),
			contentType: r.Header.Get("Content-Type"),
			cookie: r.Header.Get("Cookie"),
			csrf: r.Header.Get("X-CSRF-Token"),
			trace: r.Header.Get("X-Client-Trace"),
			body: body, contentLength: r.ContentLength,
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("X-Import-Result", "created")
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"lesson_id":42}`)
	}))
	defer importDOCX.Close()

	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	part, err := writer.CreateFormFile("document", "lesson.docx")
	if err != nil {
		t.Fatal(err)
	}
	fileBytes := []byte("PK\\x03\\x04-docx-payload")
	if _, err := part.Write(fileBytes); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	wantBody := append([]byte(nil), payload.Bytes()...)
	wantContentType := writer.FormDataContentType()

	upstreams := testUpstreams()
	upstreams.ImportDOCX = importDOCX.URL
	proxy, err := NewProxy(upstreams, "gateway-secret")
	if err != nil {
		t.Fatal(err)
	}
	gateway := httptest.NewServer(proxy)
	defer gateway.Close()

	request, err := http.NewRequest(
		http.MethodPost,
		gateway.URL+"/api/v1/staff/admin/courses/42/import/docx?source=admin&mode=append",
		bytes.NewReader(wantBody),
	)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", wantContentType)
	request.Header.Set("Cookie", "staff_session=opaque; staff_csrf=csrf")
	request.Header.Set("X-CSRF-Token", "csrf")
	request.Header.Set("X-Client-Trace", "multipart-regression")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	responseBody, readErr := io.ReadAll(response.Body)
	_ = response.Body.Close()
	if readErr != nil {
		t.Fatal(readErr)
	}
	if response.StatusCode != http.StatusCreated || string(responseBody) != `{"lesson_id":42}` {
		t.Fatalf("response = (%d, %q), want (201, lesson JSON)", response.StatusCode, responseBody)
	}
	if response.Header.Get("Content-Type") != "application/json; charset=utf-8" ||
		response.Header.Get("X-Import-Result") != "created" {
		t.Fatalf("upstream response headers were not preserved: %v", response.Header)
	}

	got := <-observedRequests
	if got.method != http.MethodPost ||
		got.requestURI != "/api/v1/staff/admin/courses/42/import/docx?source=admin&mode=append" ||
		got.contentType != wantContentType ||
		got.cookie != "staff_session=opaque; staff_csrf=csrf" ||
		got.csrf != "csrf" ||
		got.trace != "multipart-regression" ||
		got.contentLength != int64(len(wantBody)) ||
		!bytes.Equal(got.body, wantBody) {
		t.Fatalf("multipart upload contract changed in Gateway: method=%q uri=%q contentType=%q contentLength=%d bodyEqual=%v headers=%+v",
			got.method, got.requestURI, got.contentType, got.contentLength, bytes.Equal(got.body, wantBody), got)
	}
}
