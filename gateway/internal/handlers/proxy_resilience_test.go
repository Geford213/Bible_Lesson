package handlers

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestUpstreamTransportUsesFiniteConnectionAndHeaderTimeouts(t *testing.T) {
	transport := newUpstreamTransport()
	defer transport.CloseIdleConnections()

	if transport.TLSHandshakeTimeout <= 0 {
		t.Fatal("TLS handshake timeout must be finite")
	}
	if transport.ResponseHeaderTimeout <= 0 {
		t.Fatal("upstream response header timeout must be finite")
	}
	if transport.IdleConnTimeout <= 0 || transport.MaxConnsPerHost <= 0 {
		t.Fatal("upstream connection pool must be bounded")
	}
}

func TestReverseProxyReturnsServiceUnavailableOnUpstreamHeaderTimeout(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newReverseProxy(target, "gateway-secret")
	transport := proxy.Transport.(*http.Transport)
	transport.ResponseHeaderTimeout = 25 * time.Millisecond
	defer transport.CloseIdleConnections()

	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil)
	proxy.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503; body=%q", recorder.Code, recorder.Body.String())
	}
}

func TestReverseProxyPreservesUpstreamHTTP500(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, "upstream failure")
	}))
	defer upstream.Close()

	target, err := url.Parse(upstream.URL)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newReverseProxy(target, "gateway-secret")
	defer proxy.Transport.(*http.Transport).CloseIdleConnections()

	recorder := httptest.NewRecorder()
	proxy.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/courses", nil))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", recorder.Code)
	}
	if recorder.Body.String() != "upstream failure" {
		t.Fatalf("body = %q, want upstream body", recorder.Body.String())
	}
}
