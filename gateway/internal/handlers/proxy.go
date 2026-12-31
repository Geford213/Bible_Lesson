package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Upstreams struct {
	Auth       string
	User       string
	Lessons    string
	ImportDOCX string
}

type route struct {
	path    string
	pattern bool
	target  *httputil.ReverseProxy
	service string
}

type routeDefinition struct {
	path    string
	pattern bool
	service string
	rawURL  string
}

// Proxy is the public API edge. It intentionally contains no business logic:
// authentication, authorization, CSRF and request validation remain owned by
// the service that implements each endpoint.
type Proxy struct {
	routes []route
	healthURLs []string
}

func NewProxy(upstreams Upstreams, trustedProxyCIDRs ...*net.IPNet) (*Proxy, error) {
	definitions := []routeDefinition{
		// DOCX course imports are more specific than the lessons course-authoring
		// routes. Longest-match ordering makes this exception deterministic.
		{"/api/v1/staff/admin/courses/*/import/docx/**", true, "importdocx", upstreams.ImportDOCX},
		{"/api/v1/staff/admin/import/docx/", false, "importdocx", upstreams.ImportDOCX},

		// Auth Service owns staff and Mini App authentication.
		{"/api/v1/staff/auth/", false, "auth-service", upstreams.Auth},
		{"/api/v1/miniapp/auth/", false, "auth-service", upstreams.Auth},

		// User Service owns staff accounts, student profiles, conversations,
		// staff Telegram preferences and referral links.
		{"/api/v1/staff/admin/staff", false, "user-service", upstreams.User},
		{"/api/v1/staff/admin/students", false, "user-service", upstreams.User},
		{"/api/v1/staff/admin/audit-events", false, "user-service", upstreams.User},
		{"/api/v1/staff/students", false, "user-service", upstreams.User},
		{"/api/v1/staff/conversations", false, "user-service", upstreams.User},
		{"/api/v1/staff/telegram", false, "user-service", upstreams.User},
		{"/api/v1/staff/referral-link", false, "user-service", upstreams.User},
		{"/api/v1/miniapp/registration", false, "user-service", upstreams.User},
		{"/api/v1/miniapp/privacy/", false, "user-service", upstreams.User},
		{"/api/v1/miniapp/conversation", false, "user-service", upstreams.User},

		// Lessons owns public catalog, authoring, course runs and review flows.
		{"/api/v1/courses", false, "lessons", upstreams.Lessons},
		{"/api/v1/lessons", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/course-learning/", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/dashboard", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/course-categories", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/courses", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/lesson-versions", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/admin/lessons", false, "lessons", upstreams.Lessons},
		{"/api/v1/staff/courses", false, "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/bootstrap", false, "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/courses/", false, "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/course-runs/", false, "lessons", upstreams.Lessons},
		{"/api/v1/miniapp/lesson-enrollments/", false, "lessons", upstreams.Lessons},
	}

	targets := make(map[string]*httputil.ReverseProxy, 4)
	rawURLs := map[string]string{
		"auth-service": upstreams.Auth,
		"user-service": upstreams.User,
		"lessons":      upstreams.Lessons,
		"importdocx":   upstreams.ImportDOCX,
	}
	p := &Proxy{routes: make([]route, 0, len(definitions)), healthURLs: make([]string, 0, len(rawURLs))}
	for _, serviceName := range []string{"auth-service", "user-service", "lessons", "importdocx"} {
		upstream, err := parseUpstream(rawURLs[serviceName])
		if err != nil {
			return nil, fmt.Errorf("invalid health upstream for %s: %w", serviceName, err)
		}
		p.healthURLs = append(p.healthURLs, strings.TrimRight(upstream.String(), "/")+"/health/ready")
	}

	for _, definition := range definitions {
		target := targets[definition.service]
		if target == nil {
			upstream, err := parseUpstream(rawURLs[definition.service])
			if err != nil {
				return nil, fmt.Errorf("invalid upstream for %s: %w", definition.service, err)
			}
			target = newReverseProxy(upstream, trustedProxyCIDRs...)
			targets[definition.service] = target
		}
		p.routes = append(p.routes, route{
			path: definition.path, pattern: definition.pattern,
			target: target, service: definition.service,
		})
	}

	// More specific routes must win when a public path can match more than one
	// definition (notably course DOCX import vs. lesson authoring).
	sort.SliceStable(p.routes, func(i, j int) bool {
		if len(p.routes[i].path) == len(p.routes[j].path) {
			return strings.Count(p.routes[i].path, "*") < strings.Count(p.routes[j].path, "*")
		}
		return len(p.routes[i].path) > len(p.routes[j].path)
	})
	return p, nil
}

// newUpstreamTransport bounds connection establishment and time spent waiting
// for the first upstream response headers. Client.Timeout stays unset so SSE,
// WebSocket upgrades and long response streams are not cut off after headers.
func newUpstreamTransport() *http.Transport {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = dialer.DialContext
	transport.TLSHandshakeTimeout = 5 * time.Second
	transport.ResponseHeaderTimeout = 30 * time.Second
	transport.ExpectContinueTimeout = time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.MaxIdleConns = 128
	transport.MaxIdleConnsPerHost = 32
	transport.MaxConnsPerHost = 64
	return transport
}

func newReverseProxy(target *url.URL, trustedProxyCIDRs ...*net.IPNet) *httputil.ReverseProxy {
	proxy := &httputil.ReverseProxy{
		Rewrite: func(proxyRequest *httputil.ProxyRequest) {
			incoming := proxyRequest.In
			outgoing := proxyRequest.Out

			publicHost := incoming.Host
			clientIP := remoteIP(incoming.RemoteAddr)
			trusted := isTrustedProxy(clientIP, trustedProxyCIDRs)

			forwardedProto := "http"
			if incoming.TLS != nil {
				forwardedProto = "https"
			}

			forwardedFor := ""
			if clientIP != nil {
				forwardedFor = clientIP.String()
			}
			if trusted {
				if proto := strings.ToLower(strings.TrimSpace(incoming.Header.Get("X-Forwarded-Proto"))); proto == "http" || proto == "https" {
					forwardedProto = proto
				}
				// Nginx overwrites this header with the validated immediate client
				// address. Accept only one IP literal; never pass a client-supplied
				// comma-separated forwarding chain through the trust boundary.
				if clientAddress := net.ParseIP(strings.TrimSpace(incoming.Header.Get("X-Forwarded-For"))); clientAddress != nil {
					forwardedFor = clientAddress.String()
				}
			}

			// Rewrite mode lets the Gateway own the forwarding headers end-to-end.
			// Unlike Director mode, ReverseProxy will not append the peer address
			// again after this function returns.
			proxyRequest.SetURL(target)
			// Preserve the browser-visible authority for upstream same-origin checks.
			// SetURL changes Out.Host to the internal service host by default.
			outgoing.Host = publicHost
			outgoing.Header.Set("X-Forwarded-Host", publicHost)
			outgoing.Header.Set("X-Forwarded-Proto", forwardedProto)
			if forwardedFor != "" {
				outgoing.Header.Set("X-Forwarded-For", forwardedFor)
			} else {
				outgoing.Header.Del("X-Forwarded-For")
			}

			// Public requests never carry service credentials. Strip client-supplied
			// values instead of injecting a shared secret into every upstream request.
			outgoing.Header.Del(servicehttp.InternalServiceTokenHeader)
		},
		Transport:    newUpstreamTransport(),
		FlushInterval: -1,
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			writeError(w, http.StatusServiceUnavailable, "service_unavailable")
		},
	}
	return proxy
}

func remoteIP(remoteAddr string) net.IP {
	host, _, err := net.SplitHostPort(strings.TrimSpace(remoteAddr))
	if err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(strings.TrimSpace(remoteAddr))
}

func isTrustedProxy(ip net.IP, trusted []*net.IPNet) bool {
	if ip == nil {
		return false
	}
	for _, network := range trusted {
		if network != nil && network.Contains(ip) {
			return true
		}
	}
	return false
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/health/live" || r.URL.Path == "/health/ready" {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.URL.Path == "/health/live" {
			servicehttp.LiveHandler("gateway").ServeHTTP(w, r)
		} else {
			servicehttp.ReadinessHandler("gateway", func(request *http.Request) error { return p.CheckReady(request.Context()) }).ServeHTTP(w, r)
		}
		return
	}

	// Service-only contracts are never reachable through the public edge,
	// regardless of method or any caller-supplied forwarding headers.
	if isInternalPath(r.URL.Path) {
		writeError(w, http.StatusNotFound, "not_found")
		return
	}

	if candidate := p.findRoute(r.URL.Path); candidate != nil {
		candidate.target.ServeHTTP(w, r)
		return
	}
	writeError(w, http.StatusNotFound, "not_found")
}

func (p *Proxy) findRoute(path string) *route {
	for i := range p.routes {
		if routeMatches(path, p.routes[i]) {
			return &p.routes[i]
		}
	}
	return nil
}

func routeMatches(path string, candidate route) bool {
	if candidate.pattern {
		return matchPathPattern(candidate.path, path)
	}
	prefix := strings.TrimSuffix(candidate.path, "/")
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

// matchPathPattern supports * for one segment and ** for the remaining path.
// It is used only for the known nested course import exception.
func matchPathPattern(pattern, path string) bool {
	patternParts := splitPath(pattern)
	pathParts := splitPath(path)
	for i, part := range patternParts {
		if part == "**" {
			return true
		}
		if i >= len(pathParts) {
			return false
		}
		if part != "*" && part != pathParts[i] {
			return false
		}
	}
	return len(patternParts) == len(pathParts)
}

func splitPath(path string) []string {
	path = strings.Trim(path, "/")
	if path == "" {
		return nil
	}
	return strings.Split(path, "/")
}

func isInternalPath(path string) bool {
	return path == "/internal" || strings.HasPrefix(path, "/internal/")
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


// CheckReady verifies every public API owner, not merely the Gateway listener.
// A bounded per-upstream timeout prevents a single failed service from hanging
// the readiness probe; Docker Compose can then hold edge traffic until all
// mandatory backend services are accepting requests.
func (p *Proxy) CheckReady(parent context.Context) error {
	if p == nil || len(p.healthURLs) == 0 {
		return errors.New("gateway has no configured upstream health checks")
	}
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 750 * time.Millisecond}
	for _, healthURL := range p.healthURLs {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
		if err != nil {
			return fmt.Errorf("create upstream readiness request: %w", err)
		}
		response, err := client.Do(request)
		if err != nil {
			return fmt.Errorf("upstream %s is not ready: %w", healthURL, err)
		}
		_ = response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 300 {
			return fmt.Errorf("upstream %s readiness returned HTTP %d", healthURL, response.StatusCode)
		}
	}
	return nil
}
