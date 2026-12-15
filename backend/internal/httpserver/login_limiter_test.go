package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func newClockedLoginLimiter(now *time.Time) *staffLoginLimiter {
	limiter := newStaffLoginLimiter()
	limiter.now = func() time.Time { return *now }
	return limiter
}

func failedLoginAttempt(t *testing.T, limiter *staffLoginLimiter, ip, email string) (bool, time.Duration) {
	t.Helper()
	finish, retryAfter, allowed := limiter.begin(ip, email)
	if allowed {
		finish(loginOutcomeFailure)
	}
	return allowed, retryAfter
}

func TestStaffLoginLimiterBlocksRepeatedFailuresForAccountAndIP(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, "192.0.2.10", "admin@example.test")
		if !allowed {
			t.Fatalf("attempt %d unexpectedly blocked", attempt+1)
		}
	}
	allowed, wait := failedLoginAttempt(t, limiter, "192.0.2.10", "admin@example.test")
	if allowed || wait <= 0 {
		t.Fatalf("next account/IP attempt = allowed %v, wait %s; want blocked with positive wait", allowed, wait)
	}

	allowed, _ = failedLoginAttempt(t, limiter, "192.0.2.11", "admin@example.test")
	if !allowed {
		t.Fatal("a different IP was unexpectedly blocked by the account/IP bucket")
	}

	now = now.Add(staffLoginAccountWindow)
	allowed, _ = failedLoginAttempt(t, limiter, "192.0.2.10", "admin@example.test")
	if !allowed {
		t.Fatal("attempt was not allowed after account/IP window expired")
	}
}

func TestStaffLoginLimiterBlocksDistributedMFAAttemptsAcrossDifferentIPs(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"
	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("192.0.2.%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("MFA attempt %d unexpectedly blocked before global limit", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}
	_, wait, allowed := limiter.beginTOTPAuthentication("198.51.100.10", "ADMIN@example.test")
	if allowed || wait <= 0 || wait > staffLoginGlobalAccountBlockDuration {
		t.Fatalf("distributed attempts should hit the normalized global MFA bucket; allowed=%v wait=%s", allowed, wait)
	}
}

func TestStaffMFAAuthenticationEnforcesFixedNonExtendableCooldown(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, delay, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("distributed-source-%d", attempt+1), email,
		)
		wantDelay := staffLoginGlobalProgressiveDelay(attempt)
		if !allowed || delay != wantDelay {
			t.Fatalf("distributed MFA failure %d: allowed=%v delay=%s want=%s", attempt+1, allowed, delay, wantDelay)
		}
		finish(LoginOutcomeFailure)
	}

	_, wait, allowed := limiter.beginTOTPAuthentication("owner-source", email)
	if allowed || wait != staffLoginGlobalAccountBlockDuration {
		t.Fatalf("global MFA threshold must start a fixed cooldown; allowed=%v wait=%s", allowed, wait)
	}
	originalDeadline := now.Add(wait)
	now = now.Add(5 * time.Minute)
	_, secondWait, allowed := limiter.beginTOTPAuthentication("another-source", email)
	if allowed || secondWait != originalDeadline.Sub(now) {
		t.Fatalf("blocked request extended/reset MFA cooldown: allowed=%v wait=%s want=%s",
			allowed, secondWait, originalDeadline.Sub(now))
	}
	now = originalDeadline
	finish, _, allowed := limiter.beginTOTPAuthentication("owner-after-cooldown", email)
	if !allowed {
		t.Fatal("MFA authentication was not allowed after the fixed cooldown expired")
	}
	finish(LoginOutcomeNeutral)
}

func TestStaffMFAAuthenticationRejectsGlobalConcurrencyOverflow(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	finishers := make([]func(loginAttemptOutcome), 0, staffLoginGlobalAccountConcurrency)

	for attempt := 0; attempt < staffLoginGlobalAccountConcurrency; attempt++ {
		finish, delay, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("parallel-source-%d", attempt+1), "admin@example.test",
		)
		if !allowed || delay != 0 {
			t.Fatalf("global MFA parallel slot %d: allowed=%v delay=%s", attempt+1, allowed, delay)
		}
		finishers = append(finishers, finish)
	}

	_, wait, allowed := limiter.beginTOTPAuthentication("parallel-source-overflow", "admin@example.test")
	if allowed || wait <= 0 {
		t.Fatalf("global MFA concurrency overflow must be rejected; allowed=%v wait=%s", allowed, wait)
	}
	for _, finish := range finishers {
		finish(LoginOutcomeNeutral)
	}

	finish, _, allowed := limiter.beginTOTPAuthentication("parallel-after-release", "admin@example.test")
	if !allowed {
		t.Fatal("global MFA slot was not released after reservations were completed")
	}
	finish(LoginOutcomeNeutral)
}

func TestStaffLoginAuthenticationStillEnforcesIPAndConcurrencyLimits(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)

	for attempt := 0; attempt < staffLoginIPFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginAuthentication(
			"same-source", fmt.Sprintf("staff-%d@example.test", attempt),
		)
		if !allowed {
			t.Fatalf("IP failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}
	if _, wait, allowed := limiter.beginAuthentication("same-source", "other@example.test"); allowed || wait <= 0 {
		t.Fatalf("IP limit was bypassed by authentication mode: allowed=%v wait=%s", allowed, wait)
	}

	concurrencyLimiter := newClockedLoginLimiter(&now)
	finishers := make([]func(loginAttemptOutcome), 0, staffLoginAccountConcurrency)
	for attempt := 0; attempt < staffLoginAccountConcurrency; attempt++ {
		finish, _, allowed := concurrencyLimiter.beginAuthentication("parallel-source", "admin@example.test")
		if !allowed {
			t.Fatalf("authentication reservation %d unexpectedly blocked", attempt+1)
		}
		finishers = append(finishers, finish)
	}
	if _, wait, allowed := concurrencyLimiter.beginAuthentication("parallel-source", "admin@example.test"); allowed || wait <= 0 {
		t.Fatalf("IP/account concurrency limit bypassed: allowed=%v wait=%s", allowed, wait)
	}
	for _, finish := range finishers {
		finish(LoginOutcomeNeutral)
	}
}

func TestStaffLoginLimiterBlocksIPAcrossDifferentAccounts(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)

	for attempt := 0; attempt < staffLoginIPFailureLimit; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, "192.0.2.20", fmt.Sprintf("user-%d@example.test", attempt))
		if !allowed {
			t.Fatalf("attempt %d unexpectedly blocked before IP limit", attempt+1)
		}
	}
	allowed, wait := failedLoginAttempt(t, limiter, "192.0.2.20", "another-user@example.test")
	if allowed || wait <= 0 {
		t.Fatalf("IP should be blocked across accounts; got allowed=%v wait=%s", allowed, wait)
	}
}

func TestSuccessfulLoginResetsAccountBucketsButNotIPBucket(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)

	for attempt := 0; attempt < staffLoginAccountFailureLimit-1; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, "192.0.2.30", "staff@example.test")
		if !allowed {
			t.Fatalf("failure attempt %d unexpectedly blocked", attempt+1)
		}
	}

	finish, _, allowed := limiter.begin("192.0.2.30", "staff@example.test")
	if !allowed {
		t.Fatal("valid login attempt unexpectedly blocked before limit")
	}
	finish(loginOutcomeSuccess)

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, "192.0.2.30", "staff@example.test")
		if !allowed {
			t.Fatalf("account/IP counter was not reset after success at attempt %d", attempt+1)
		}
	}
	_, _, allowed = limiter.begin("192.0.2.30", "staff@example.test")
	if allowed {
		t.Fatal("account/IP bucket should be blocked after threshold failures following success")
	}
}

func TestStaffLoginLimiterBoundsConcurrentAttempts(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	finishers := make([]func(loginAttemptOutcome), 0, staffLoginAccountConcurrency)
	for attempt := 0; attempt < staffLoginAccountConcurrency; attempt++ {
		finish, _, allowed := limiter.begin("192.0.2.40", "admin@example.test")
		if !allowed {
			t.Fatalf("concurrent attempt %d unexpectedly blocked", attempt+1)
		}
		finishers = append(finishers, finish)
	}
	_, wait, allowed := limiter.begin("192.0.2.40", "admin@example.test")
	if allowed || wait <= 0 {
		t.Fatalf("over-concurrent attempt should be blocked, got allowed=%v wait=%s", allowed, wait)
	}
	for _, finish := range finishers {
		finish(loginOutcomeNeutral)
	}
}

func TestStaffLoginLimiterMemoryIsBounded(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	limiter.maxEntries = 4
	for i := 0; i < 20; i++ {
		finish, _, allowed := limiter.begin(fmt.Sprintf("192.0.2.%d", i+1), fmt.Sprintf("user-%d@example.test", i))
		if !allowed {
			t.Fatalf("attempt %d was unexpectedly blocked while idle entries could be evicted", i)
		}
		finish(loginOutcomeNeutral)
		if len(limiter.entries) > limiter.maxEntries {
			t.Fatalf("limiter entries = %d, max = %d", len(limiter.entries), limiter.maxEntries)
		}
	}
}

func TestLoginClientIPTrustsXRealIPOnlyFromConfiguredProxy(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "172.30.250.10:8080"
	request.Header.Set("X-Real-IP", "198.51.100.27")

	var got string
	wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = loginClientIP(r)
	}), mustParseTrustedProxyCIDRs(t, "172.30.250.10/32"))
	wrapped.ServeHTTP(httptest.NewRecorder(), request)
	if got != "198.51.100.27" {
		t.Fatalf("loginClientIP() = %q, want X-Real-IP from trusted proxy", got)
	}
}

func TestLoginClientIPIgnoresSpoofedXRealIPFromUntrustedSource(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "192.0.2.5:1234"
	request.Header.Set("X-Real-IP", "198.51.100.27")

	var got string
	wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = loginClientIP(r)
	}), mustParseTrustedProxyCIDRs(t, "172.30.250.10/32"))
	wrapped.ServeHTTP(httptest.NewRecorder(), request)
	if got != "192.0.2.5" {
		t.Fatalf("loginClientIP() = %q, want actual remote IPv4", got)
	}
}

func TestLoginClientIPFallsBackWhenTrustedProxyHeaderIsInvalid(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "172.30.250.10:8080"
	request.Header.Set("X-Real-IP", "not-an-ip")

	var got string
	wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = loginClientIP(r)
	}), mustParseTrustedProxyCIDRs(t, "172.30.250.10/32"))
	wrapped.ServeHTTP(httptest.NewRecorder(), request)
	if got != "172.30.250.10" {
		t.Fatalf("loginClientIP() = %q, want proxy RemoteAddr fallback", got)
	}
}

func TestLoginClientIPSupportsIPv4AndIPv6(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		remoteAddr string
		proxyCIDR  string
		xRealIP    string
		want       string
	}{
		{
			name:       "IPv4 peer and client",
			remoteAddr: "172.30.250.10:8080",
			proxyCIDR:  "172.30.250.10/32",
			xRealIP:    "203.0.113.8",
			want:       "203.0.113.8",
		},
		{
			name:       "IPv6 peer and client",
			remoteAddr: "[2001:db8:ffff::10]:8080",
			proxyCIDR:  "2001:db8:ffff::10/128",
			xRealIP:    "2001:db8::8",
			want:       "2001:db8::8",
		},
		{
			name:       "IPv6 untrusted peer",
			remoteAddr: "[2001:db8:ffff::11]:8080",
			proxyCIDR:  "2001:db8:ffff::10/128",
			xRealIP:    "2001:db8::8",
			want:       "2001:db8:ffff::11",
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
			request.RemoteAddr = test.remoteAddr
			request.Header.Set("X-Real-IP", test.xRealIP)

			var got string
			wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				got = loginClientIP(r)
			}), mustParseTrustedProxyCIDRs(t, test.proxyCIDR))
			wrapped.ServeHTTP(httptest.NewRecorder(), request)
			if got != test.want {
				t.Fatalf("loginClientIP() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestLoginClientIPWithoutTrustedProxyCIDRsIgnoresXRealIP(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "192.0.2.5:1234"
	request.Header.Set("X-Real-IP", "198.51.100.27")

	if got := loginClientIP(request); got != "192.0.2.5" {
		t.Fatalf("loginClientIP() = %q, want actual remote IP with no trusted proxies", got)
	}
}

func TestLoginClientIPNeverUsesXForwardedFor(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "172.30.250.10:8080"
	request.Header.Set("X-Forwarded-For", "203.0.113.8, 198.51.100.10")

	var got string
	wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = loginClientIP(r)
	}), mustParseTrustedProxyCIDRs(t, "172.30.250.10/32"))
	wrapped.ServeHTTP(httptest.NewRecorder(), request)
	if got != "172.30.250.10" {
		t.Fatalf("loginClientIP() = %q, want RemoteAddr; X-Forwarded-For must be ignored", got)
	}
}

func TestLoginClientIPReturnsUnknownForInvalidRemoteAddress(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "not-a-network-address"
	request.Header.Set("X-Real-IP", "198.51.100.27")

	if got := loginClientIP(request); got != "unknown" {
		t.Fatalf("loginClientIP() = %q, want unknown for invalid RemoteAddr", got)
	}
}

func mustParseTrustedProxyCIDRs(t *testing.T, cidrs ...string) []*net.IPNet {
	t.Helper()
	networks := make([]*net.IPNet, 0, len(cidrs))
	for _, cidr := range cidrs {
		_, network, err := net.ParseCIDR(cidr)
		if err != nil {
			t.Fatalf("parse test proxy CIDR %q: %v", cidr, err)
		}
		networks = append(networks, network)
	}
	return networks
}

func TestSuccessfulMFALoginResetsAccountBucketsButKeepsIPFailures(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	ip := "192.0.2.90"
	email := "staff@example.test"

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, ip, email)
		if !allowed {
			t.Fatalf("account failure %d unexpectedly blocked", attempt+1)
		}
	}
	if err := limiter.RecordSuccessfulLogin(context.Background(), ip, email); err != nil {
		t.Fatal(err)
	}
	finish, _, allowed := limiter.begin("192.0.2.91", email)
	if !allowed {
		t.Fatal("account-global bucket was not reset after successful MFA")
	}
	finish(loginOutcomeNeutral)

	for attempt := 0; attempt < staffLoginIPFailureLimit-staffLoginAccountFailureLimit; attempt++ {
		allowed, _ := failedLoginAttempt(t, limiter, ip, fmt.Sprintf("other-%d@example.test", attempt))
		if !allowed {
			t.Fatalf("IP failure %d unexpectedly blocked", attempt+1)
		}
	}
	if err := limiter.RecordSuccessfulLogin(context.Background(), ip, email); err != nil {
		t.Fatal(err)
	}
	_, wait, allowed := limiter.begin(ip, "different-account@example.test")
	if allowed || wait <= 0 {
		t.Fatalf("IP-wide failure bucket should remain blocked; allowed=%v wait=%s", allowed, wait)
	}
}

func TestStaffMFACooldownIsClearedAfterSuccessfulAuthentication(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("cooldown-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("MFA attempt %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}
	if _, wait, allowed := limiter.beginTOTPAuthentication("blocked-source", email); allowed || wait <= 0 {
		t.Fatalf("global MFA cooldown was not activated: allowed=%v wait=%s", allowed, wait)
	}
	if err := limiter.RecordSuccessfulLogin(context.Background(), "owner-source", email); err != nil {
		t.Fatal(err)
	}
	finish, _, allowed := limiter.beginTOTPAuthentication("owner-source", email)
	if !allowed {
		t.Fatal("successful full authentication did not clear the MFA cooldown")
	}
	finish(LoginOutcomeNeutral)
}

func TestStaffLoginLimiterCountsOutstandingMFAReservationsAgainstGlobalFailureLimit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < staffLoginGlobalFailureLimit-1; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("reserved-budget-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("MFA failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	finish, _, allowed := limiter.beginTOTPAuthentication("last-budget-source", email)
	if !allowed {
		t.Fatal("the final available global MFA attempt was not admitted")
	}
	if _, wait, allowed := limiter.beginTOTPAuthentication("parallel-overflow-source", email); allowed || wait <= 0 {
		t.Fatalf("parallel request passed the reserved MFA budget: allowed=%v wait=%s", allowed, wait)
	}
	finish(LoginOutcomeFailure)
	if _, wait, allowed := limiter.beginTOTPAuthentication("after-threshold-source", email); allowed || wait != staffLoginGlobalAccountBlockDuration {
		t.Fatalf("MFA cooldown did not start after the final reserved failure: allowed=%v wait=%s", allowed, wait)
	}
}

func TestStaffLoginProgressiveDelaySchedule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		failures int
		want     time.Duration
	}{
		{failures: 0, want: 0},
		{failures: 4, want: 0},
		{failures: 5, want: staffLoginGlobalDelayAfterFive},
		{failures: 9, want: staffLoginGlobalDelayAfterFive},
		{failures: 10, want: staffLoginGlobalDelayAfterTen},
		{failures: 14, want: staffLoginGlobalDelayAfterTen},
		{failures: 15, want: staffLoginGlobalDelayAfterFifteen},
		{failures: 19, want: staffLoginGlobalDelayAfterFifteen},
	}
	for _, test := range tests {
		if got := staffLoginGlobalProgressiveDelay(test.failures); got != test.want {
			t.Errorf("delay at %d failures = %s, want %s", test.failures, got, test.want)
		}
	}
}

func TestStaffPasswordAndMFAHaveIndependentGlobalBuckets(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name          string
		fail          func(*staffLoginLimiter, string, string) (func(loginAttemptOutcome), time.Duration, bool)
		other         func(*staffLoginLimiter, string, string) (func(loginAttemptOutcome), time.Duration, bool)
		expectBlocked bool
	}{
		{
			name:  "password failures do not consume TOTP bucket",
			fail:  (*staffLoginLimiter).beginPasswordAuthentication,
			other: (*staffLoginLimiter).beginTOTPAuthentication,
		},
		{
			name:  "password failures do not consume Recovery Code bucket",
			fail:  (*staffLoginLimiter).beginPasswordAuthentication,
			other: (*staffLoginLimiter).beginRecoveryCodeAuthentication,
		},
		{
			name:          "TOTP failures do not consume password bucket",
			fail:          (*staffLoginLimiter).beginTOTPAuthentication,
			other:         (*staffLoginLimiter).beginPasswordAuthentication,
			expectBlocked: true,
		},
		{
			name:          "Recovery Code failures do not consume password bucket",
			fail:          (*staffLoginLimiter).beginRecoveryCodeAuthentication,
			other:         (*staffLoginLimiter).beginPasswordAuthentication,
			expectBlocked: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
			limiter := newClockedLoginLimiter(&now)
			const email = "admin@example.test"
			for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
				finish, _, allowed := test.fail(limiter, fmt.Sprintf("192.0.2.%d", attempt+1), email)
				if !allowed {
					t.Fatalf("factor failure %d unexpectedly blocked", attempt+1)
				}
				finish(LoginOutcomeFailure)
			}
			finish, _, allowed := test.other(limiter, "198.51.100.200", email)
			if !allowed {
				t.Fatal("failures in password and MFA buckets must be independent")
			}
			finish(LoginOutcomeNeutral)

			finish, wait, allowed := test.fail(limiter, "198.51.100.201", email)
			if test.expectBlocked {
				if allowed || wait <= 0 {
					t.Fatalf("MFA factor at global threshold was not blocked: allowed=%v wait=%s", allowed, wait)
				}
				return
			}
			if !allowed || wait != staffLoginGlobalPasswordProgressiveDelay(staffLoginGlobalFailureLimit) {
				t.Fatalf("password throttle must delay but not block: allowed=%v delay=%s", allowed, wait)
			}
			finish(LoginOutcomeNeutral)
		})
	}
}

func TestStaffTOTPAndRecoveryHaveSeparateCountersAndSharedGlobalMFALimit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < 12; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("totp-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("TOTP failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}
	for attempt := 0; attempt < 8; attempt++ {
		finish, _, allowed := limiter.beginRecoveryCodeAuthentication(
			fmt.Sprintf("recovery-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("Recovery Code failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	totpKeys := loginRateKeysForFactor("inspection-source", email, staffLoginFactorTOTP)
	recoveryKeys := loginRateKeysForFactor("inspection-source", email, staffLoginFactorRecovery)
	if totpKeys[2].value == recoveryKeys[2].value {
		t.Fatal("TOTP and Recovery Code method counters unexpectedly share the same key")
	}
	if totpKeys[3].value != recoveryKeys[3].value {
		t.Fatal("TOTP and Recovery Code must share the same account-global MFA key")
	}

	limiter.mu.Lock()
	totpFailures := limiter.entries[totpKeys[2].value].Value.(*loginRateEntry).failures
	recoveryFailures := limiter.entries[recoveryKeys[2].value].Value.(*loginRateEntry).failures
	globalFailures := limiter.entries[totpKeys[3].value].Value.(*loginRateEntry).failures
	limiter.mu.Unlock()
	if totpFailures != 12 || recoveryFailures != 8 || globalFailures != staffLoginGlobalFailureLimit {
		t.Fatalf("method/global failure counts = %d/%d/%d, want 12/8/%d",
			totpFailures, recoveryFailures, globalFailures, staffLoginGlobalFailureLimit)
	}

	for name, begin := range map[string]func(string, string) (func(loginAttemptOutcome), time.Duration, bool){
		"TOTP":         limiter.beginTOTPAuthentication,
		"RecoveryCode": limiter.beginRecoveryCodeAuthentication,
	} {
		if _, wait, allowed := begin("blocked-"+name, email); allowed || wait <= 0 {
			t.Fatalf("%s bypassed shared global MFA limit: allowed=%v wait=%s", name, allowed, wait)
		}
	}
}

func TestStaffUnknownMFAChallengeUsesOnlyIPFailureBucket(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("mfa-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("known-account MFA failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	finish, _, allowed := limiter.beginRecoveryCodeAuthentication("unknown-challenge-source", "")
	if !allowed {
		t.Fatal("an unknown challenge should be subject to the IP bucket, not an account-global bucket")
	}
	finish(LoginOutcomeNeutral)

	if _, wait, allowed := limiter.beginRecoveryCodeAuthentication("another-known-source", email); allowed || wait <= 0 {
		t.Fatalf("unknown challenge request affected the real account bucket: allowed=%v wait=%s", allowed, wait)
	}
}

func TestPasswordAuthenticatedChallengeCreationDoesNotResetMFABucket(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < staffLoginGlobalFailureLimit-1; attempt++ {
		finish, _, allowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("mfa-source-%d", attempt+1), email,
		)
		if !allowed {
			t.Fatalf("MFA failure %d unexpectedly blocked", attempt+1)
		}
		finish(LoginOutcomeFailure)
	}

	// A correct password creates a new MFA challenge, but must not clear the
	// previous challenges' account-global second-factor failures.
	passwordFinish, _, allowed := limiter.beginPasswordAuthentication("password-source", email)
	if !allowed {
		t.Fatal("password stage should use its independent global bucket")
	}
	passwordFinish(LoginOutcomeNeutral)

	mfaFinish, _, allowed := limiter.beginRecoveryCodeAuthentication("last-recovery-source", email)
	if !allowed {
		t.Fatal("the last MFA attempt should still be available before the threshold")
	}
	mfaFinish(LoginOutcomeFailure)
	if _, wait, allowed := limiter.beginTOTPAuthentication("after-threshold-source", email); allowed || wait != staffLoginGlobalAccountBlockDuration {
		t.Fatalf("MFA counter was reset by password challenge creation: allowed=%v wait=%s", allowed, wait)
	}
}

func TestSuccessfulAuthenticationClearsPasswordTOTPAndRecoveryBuckets(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < 40; attempt++ {
		passwordFinish, delay, passwordAllowed := limiter.beginPasswordAuthentication(
			fmt.Sprintf("192.0.2.%d", attempt+1), email,
		)
		if !passwordAllowed || delay != staffLoginGlobalPasswordProgressiveDelay(attempt) {
			t.Fatalf("password failure %d: allowed=%v delay=%s", attempt+1, passwordAllowed, delay)
		}
		passwordFinish(LoginOutcomeFailure)
	}
	for attempt := 0; attempt < staffLoginGlobalFailureLimit/2; attempt++ {
		totpFinish, _, totpAllowed := limiter.beginTOTPAuthentication(
			fmt.Sprintf("198.51.100.%d", attempt+1), email,
		)
		if !totpAllowed {
			t.Fatalf("TOTP failure %d unexpectedly blocked", attempt+1)
		}
		totpFinish(LoginOutcomeFailure)

		recoveryFinish, _, recoveryAllowed := limiter.beginRecoveryCodeAuthentication(
			fmt.Sprintf("203.0.113.%d", attempt+1), email,
		)
		if !recoveryAllowed {
			t.Fatalf("Recovery Code failure %d unexpectedly blocked", attempt+1)
		}
		recoveryFinish(LoginOutcomeFailure)
	}
	passwordFinish, passwordDelay, passwordAllowed := limiter.beginPasswordAuthentication("before-success", email)
	if !passwordAllowed || passwordDelay != staffLoginGlobalDelayAfterFifteen {
		t.Fatalf("password bucket should be throttled but not locked before success: allowed=%v delay=%s",
			passwordAllowed, passwordDelay)
	}
	passwordFinish(LoginOutcomeNeutral)
	if _, _, allowed := limiter.beginTOTPAuthentication("blocked-totp-source", email); allowed {
		t.Fatal("MFA bucket should be blocked before successful full authentication")
	}
	if err := limiter.RecordSuccessfulLogin(context.Background(), "owner-source", email); err != nil {
		t.Fatal(err)
	}
	for name, begin := range map[string]func(string, string) (func(loginAttemptOutcome), time.Duration, bool){
		"password":     limiter.beginPasswordAuthentication,
		"TOTP":         limiter.beginTOTPAuthentication,
		"RecoveryCode": limiter.beginRecoveryCodeAuthentication,
	} {
		finish, _, allowed := begin("owner-"+name, email)
		if !allowed {
			t.Fatalf("%s bucket was not cleared after successful full authentication", name)
		}
		finish(LoginOutcomeNeutral)
	}
}

func TestStaffPasswordProgressiveThrottleCapsAtFiveSecondsWithoutAccountLockout(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 10, 25, 12, 0, 0, 0, time.UTC)
	limiter := newClockedLoginLimiter(&now)
	const email = "admin@example.test"

	for attempt := 0; attempt < 40; attempt++ {
		finish, delay, allowed := limiter.beginPasswordAuthentication(
			fmt.Sprintf("password-source-%d", attempt+1), email,
		)
		want := staffLoginGlobalPasswordProgressiveDelay(attempt)
		if !allowed || delay != want {
			t.Fatalf("password attempt %d: allowed=%v delay=%s want=%s", attempt+1, allowed, delay, want)
		}
		finish(LoginOutcomeFailure)
	}

	finish, delay, allowed := limiter.beginPasswordAuthentication("after-throttle-source", email)
	if !allowed || delay != 5*time.Second {
		t.Fatalf("password account must remain usable with capped delay: allowed=%v delay=%s", allowed, delay)
	}
	finish(LoginOutcomeNeutral)
}

func TestLoginClientIPRejectsUntrustedXForwardedForEvenWhenXRealIPIsPresent(t *testing.T) {
	t.Parallel()
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
	request.RemoteAddr = "192.0.2.55:4321"
	request.Header.Set("X-Forwarded-For", "198.51.100.99")
	request.Header.Set("X-Real-IP", "203.0.113.99")
	var got string
	wrapped := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got = loginClientIP(r)
	}), mustParseTrustedProxyCIDRs(t, "172.30.250.10/32"))
	wrapped.ServeHTTP(httptest.NewRecorder(), request)
	if got != "192.0.2.55" {
		t.Fatalf("got %q; untrusted forwarded headers must not override RemoteAddr", got)
	}
}


func TestLoginClientIPDistinguishesTwoClientsBehindSameTrustedProxy(t *testing.T) {
	t.Parallel()
	const trustedProxy = "172.30.250.10"
	clients := []string{"198.51.100.101", "203.0.113.202"}
	got := make([]string, 0, len(clients))

	for _, clientIP := range clients {
		request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login", nil)
		request.RemoteAddr = trustedProxy + ":8080"
		request.Header.Set("X-Real-IP", clientIP)
		request.Header.Set("X-Forwarded-For", "192.0.2.99")

		var resolved string
		handler := WithTrustedProxyCIDRs(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			resolved = loginClientIP(r)
		}), mustParseTrustedProxyCIDRs(t, trustedProxy+"/32"))
		handler.ServeHTTP(httptest.NewRecorder(), request)
		got = append(got, resolved)
	}

	if got[0] != clients[0] || got[1] != clients[1] {
		t.Fatalf("trusted proxy resolved client IPs as %v; want %v", got, clients)
	}
	if got[0] == got[1] {
		t.Fatalf("different clients behind one trusted proxy collapsed to one IP: %q", got[0])
	}
}
