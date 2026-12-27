package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Upstreams struct {
	Auth       string
	User       string
	Lessons    string
	ImportDOCX string
}

type route struct {
	prefix  string
	target  *httputil.ReverseProxy
	service string
}

type Proxy struct {
	routes []route
}

func NewProxy(upstreams Upstreams, internalToken string) (*Proxy, error) {
	definitions := []struct {
		prefix  string
		service string
		rawURL  string
	}{
		{"/api/v1/staff/admin/import/docx/", "importDOCX", upstreams.ImportDOCX},
		{"/api/v1/staff/auth/", "auth-service", upstreams.Auth},
		{"/api/v1/miniapp/auth/", "auth-service", upstreams.Auth},
		{"/api/v1/staff/admin/staff", "user-service", upstreams.User},
		{"/api/v1/staff/admin/students", "user-service", upstreams.User},
		{"/api/v1/staff/students", "user-service", upstreams.User},
		{"/api/v1/staff/conversations", "user-service", upstreams.User},
		{"/api/v1/staff/telegram/", "user-service", upstreams.User},
		{"/api/v1/staff/referral-link", "user-service", upstreams.User},
		{"/api/v1/miniapp/registration", "user-service", upstreams.User},
		{"/api/v1/miniapp/privacy/", "user-service", upstreams.User},
		{"/api/v1/miniapp/conversation", "user-service", upstreams.User},
		{"/api/v1/staff/course-learning/", "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/dashboard/", "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/course-categories", "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/courses", "lessons", upstreams.Lessons},
		{"/api/v1/staff/courses", "lessons", upstreams.Lessons},
		{"/api/v1/courses", "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/bootstrap", "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/courses/", "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/course-runs/", "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/lesson-enrollments/", "lessons", upstreams.Lessons},
	}

	p := &Proxy{}
	for _, definition := range definitions {
		target, err := parseUpstream(definition.rawURL)
		if err != nil {
			return nil, fmt.Errorf("invalid upstream for %s: %w", definition.service, err)
		}
		proxy := httputil.NewSingleHostReverseProxy(target)
		originalDirector := proxy.Director
		proxy.Director = func(req *http.Request) {
			publicHost := req.Host
			originalDirector(req)
			req.Header.Set("X-Forwarded-Host", publicHost)
			if req.TLS != nil {
				req.Header.Set("X-Forwarded-Proto", "https")
			} else {
				req.Header.Set("X-Forwarded-Proto", "http")
			}
			// Never trust a client-supplied internal token.
			req.Header.Set(servicehttp.InternalServiceTokenHeader, internalToken)
		}
		proxy.FlushInterval = -1
		proxy.ErrorHandler = func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeError(w, http.StatusServiceUnavailable, "service_unavailable")
		}
		p.routes = append(p.routes, route{
			prefix: definition.prefix, target: proxy, service: definition.service,
		})
	}
	sort.SliceStable(p.routes, func(i, j int) bool {
		return len(p.routes[i].prefix) > len(p.routes[j].prefix)
	})
	return p, nil
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/health/live":
		servicehttp.LiveHandler("gateway").ServeHTTP(w, r)
		return
	case "/health/ready":
		servicehttp.ReadinessHandler("gateway", func(*http.Request) error { return nil }).ServeHTTP(w, r)
		return
	}

	// Course-import paths overlap the lessons API path. Resolve this bounded
	// context first, then let normal course operations fall through to lessons.
	if strings.Contains(r.URL.Path, "/import/docx") {
		if proxy := p.findService("importDOCX"); proxy != nil {
			proxy.ServeHTTP(w, r)
			return
		}
	}
	for _, candidate := range p.routes {
		if strings.HasPrefix(r.URL.Path, candidate.prefix) {
			candidate.target.ServeHTTP(w, r)
			return
		}
	}
	writeError(w, http.StatusNotFound, "not_found")
}

func (p *Proxy) findService(service string) *httputil.ReverseProxy {
	for _, candidate := range p.routes {
		if candidate.service == service {
			return candidate.target
		}
	}
	return nil
}

func parseUpstream(raw string) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	if u.Scheme == "" || u.Host == "" ||
		(u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("must be an absolute http(s) URL without credentials, query or fragment")
	}
	return u, nil
}

func writeError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
