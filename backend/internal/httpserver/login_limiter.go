package httpserver

import (
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	staffLoginIPFailureLimit             = 10
	staffLoginIPWindow                   = 5 * time.Minute
	staffLoginIPConcurrencyLimit         = 4
	staffLoginAccountFailureLimit        = 5
	staffLoginAccountWindow              = 15 * time.Minute
	staffLoginAccountConcurrency         = 2
	staffLoginGlobalFailureLimit         = 20
	staffLoginGlobalAccountWindow        = 15 * time.Minute
	staffLoginGlobalAccountConcurrency   = 2
	staffLoginGlobalAccountBlockDuration = 15 * time.Minute
	staffLoginGlobalDelayAfterFive       = time.Second
	staffLoginGlobalDelayAfterTen        = 2 * time.Second
	staffLoginGlobalDelayAfterFifteen    = 5 * time.Second
	staffLoginLimiterMaxEntries          = 8192
	staffLoginConcurrentRetryDelay       = time.Second
)

type staffLoginAuthenticationFactor string

const (
	staffLoginFactorPassword staffLoginAuthenticationFactor = "password"
	staffLoginFactorTOTP     staffLoginAuthenticationFactor = "totp"
	staffLoginFactorRecovery staffLoginAuthenticationFactor = "recovery"
)

type StaffLoginAttemptOutcome uint8

const (
	LoginOutcomeNeutral StaffLoginAttemptOutcome = iota
	LoginOutcomeFailure
	LoginOutcomeSuccess
)

type loginAttemptOutcome = StaffLoginAttemptOutcome

const (
	loginOutcomeNeutral = LoginOutcomeNeutral
	loginOutcomeFailure = LoginOutcomeFailure
	loginOutcomeSuccess = LoginOutcomeSuccess
)

// StaffLoginRateLimiter coordinates attempts across app instances and fails closed on backend errors.
type StaffLoginRateLimiter interface {
	Begin(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
	Ping(context.Context) error
}

type staffLoginSuccessRecorder interface {
	RecordSuccessfulLogin(context.Context, string, string) error
}

// staffMFAStagedRateLimiter reserves a source-IP slot before challenge lookup,
// then reserves account-scoped counters without charging the IP bucket twice.
type staffMFAStagedRateLimiter interface {
	BeginMFAIPOnly(context.Context, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
	BeginMFAAccountAuthentication(context.Context, string, string, bool) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
}

type loginRatePolicy struct {
	window                 time.Duration
	failureLimit           int
	concurrencyLimit       int
	resetFailuresOnSuccess bool
	accountGlobal          bool
	hardFailureLimit       bool
}

type loginRateKey struct {
	value  string
	policy loginRatePolicy
}

type loginRateEntry struct {
	key           string
	policy        loginRatePolicy
	failures      int
	windowStarted time.Time
	blockedUntil  time.Time
	lastSeen      time.Time
	inFlight      int
}

type staffLoginLimiter struct {
	mu         sync.Mutex
	now        func() time.Time
	maxEntries int
	entries    map[string]*list.Element
	lru        *list.List
}

func newStaffLoginLimiter() *staffLoginLimiter {
	return &staffLoginLimiter{
		now:        time.Now,
		maxEntries: staffLoginLimiterMaxEntries,
		entries:    make(map[string]*list.Element),
		lru:        list.New(),
	}
}

// begin preserves the password-oriented behavior used by sensitive re-verification operations.
func (l *staffLoginLimiter) begin(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactor(clientIP, email, staffLoginFactorPassword)
}

// beginAuthentication is kept as a compatibility alias for password verification.
func (l *staffLoginLimiter) beginAuthentication(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactor(clientIP, email, staffLoginFactorPassword)
}

func (l *staffLoginLimiter) beginPasswordAuthentication(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactor(clientIP, email, staffLoginFactorPassword)
}

func (l *staffLoginLimiter) beginMFAAuthentication(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginTOTPAuthentication(clientIP, email)
}

func (l *staffLoginLimiter) beginTOTPAuthentication(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactor(clientIP, email, staffLoginFactorTOTP)
}

func (l *staffLoginLimiter) beginRecoveryCodeAuthentication(clientIP, email string) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactor(clientIP, email, staffLoginFactorRecovery)
}

func (l *staffLoginLimiter) beginWithFactor(
	clientIP, email string, factor staffLoginAuthenticationFactor,
) (func(loginAttemptOutcome), time.Duration, bool) {
	return l.beginWithFactorScope(clientIP, email, factor, true)
}

func (l *staffLoginLimiter) beginWithFactorScope(
	clientIP, email string, factor staffLoginAuthenticationFactor, includeIP bool,
) (func(loginAttemptOutcome), time.Duration, bool) {
	if l == nil {
		return nil, time.Second, false
	}
	keys := loginRateKeysForFactor(clientIP, email, factor)
	activeKeys := keys
	if factor != staffLoginFactorPassword && !staffLoginHasAccountIdentity(email) {
		// An invalid, expired or unknown challenge has no trustworthy account
		// identity. Apply only the IP bucket; never derive an account key from a challenge token.
		if includeIP {
			activeKeys = keys[:1]
		} else {
			activeKeys = nil
		}
	} else if !includeIP {
		// The IP bucket was reserved before the PostgreSQL challenge-owner lookup.
		activeKeys = keys[1:]
	}
	if len(activeKeys) == 0 {
		return nil, staffLoginConcurrentRetryDelay, false
	}

	l.mu.Lock()
	now := l.now()
	entries := make([]*loginRateEntry, len(activeKeys))
	var progressiveDelay time.Duration
	for i, key := range activeKeys {
		entry := l.entryFor(key, now)
		if entry == nil {
			l.mu.Unlock()
			return nil, staffLoginConcurrentRetryDelay, false
		}
		if wait := l.retryIfBlocked(entry, now); wait > 0 {
			l.mu.Unlock()
			return nil, wait, false
		}
		if entry.policy.accountGlobal {
			if factor != staffLoginFactorPassword &&
				entry.failures+entry.inFlight >= entry.policy.failureLimit {
				l.mu.Unlock()
				return nil, staffLoginConcurrentRetryDelay, false
			}
			if factor == staffLoginFactorPassword {
				progressiveDelay = staffLoginGlobalPasswordProgressiveDelay(entry.failures)
			} else {
				progressiveDelay = staffLoginGlobalProgressiveDelay(entry.failures)
			}
		}
		entries[i] = entry
	}
	for _, entry := range entries {
		entry.inFlight++
	}
	l.mu.Unlock()

	var once sync.Once
	finish := func(outcome loginAttemptOutcome) {
		once.Do(func() {
			l.mu.Lock()
			defer l.mu.Unlock()

			finishedAt := l.now()
			for _, key := range activeKeys {
				element, exists := l.entries[key.value]
				if !exists {
					continue
				}
				entry := element.Value.(*loginRateEntry)
				if entry.inFlight > 0 {
					entry.inFlight--
				}
				if !finishedAt.Before(entry.windowStarted.Add(entry.policy.window)) {
					entry.failures = 0
					entry.windowStarted = finishedAt
				}
				switch outcome {
				case loginOutcomeFailure:
					if entry.failures == 0 {
						entry.windowStarted = finishedAt
					}
					entry.failures++
					if factor != staffLoginFactorPassword &&
						entry.policy.accountGlobal &&
						entry.failures >= entry.policy.failureLimit &&
						entry.blockedUntil.IsZero() {
						entry.blockedUntil = finishedAt.Add(staffLoginGlobalAccountBlockDuration)
					}
				case loginOutcomeSuccess:
					if entry.policy.resetFailuresOnSuccess {
						entry.failures = 0
						entry.windowStarted = finishedAt
						entry.blockedUntil = time.Time{}
					}
				}
				entry.lastSeen = finishedAt
				l.lru.MoveToFront(element)
			}
		})
	}
	return finish, progressiveDelay, true
}

func staffLoginGlobalPasswordProgressiveDelay(failures int) time.Duration {
	// Password attempts are throttled, never account-locked. Keep the delay
	// bounded to the existing five-second maximum so an attacker cannot hold
	// the legitimate owner out for a long period.
	return staffLoginGlobalProgressiveDelay(failures)
}

func staffLoginGlobalProgressiveDelay(failures int) time.Duration {
	switch {
	case failures >= 15:
		return staffLoginGlobalDelayAfterFifteen
	case failures >= 10:
		return staffLoginGlobalDelayAfterTen
	case failures >= 5:
		return staffLoginGlobalDelayAfterFive
	default:
		return 0
	}
}

func loginRateKeys(clientIP, email string) [3]loginRateKey {
	keys := loginRateKeysForFactor(clientIP, email, staffLoginFactorPassword)
	return [3]loginRateKey{keys[0], keys[1], keys[2]}
}

func loginRateKeysForFactor(
	clientIP, email string, factor staffLoginAuthenticationFactor,
) []loginRateKey {
	clientIP = strings.TrimSpace(clientIP)
	if clientIP == "" {
		clientIP = "unknown"
	}

	normalizedEmail := strings.ToLower(strings.TrimSpace(email))
	if normalizedEmail == "" || len(normalizedEmail) > 254 {
		normalizedEmail = "<invalid-email>"
	}

	ipKey := loginRateKey{
		value: "ip:" + rateKeyDigest("ip\x00"+clientIP),
		policy: loginRatePolicy{
			window: staffLoginIPWindow, failureLimit: staffLoginIPFailureLimit,
			concurrencyLimit: staffLoginIPConcurrencyLimit, hardFailureLimit: true,
		},
	}
	accountIPKey := loginRateKey{
		value: "account-ip:" + rateKeyDigest("account-ip\x00"+clientIP+"\x00"+normalizedEmail),
		policy: loginRatePolicy{
			window: staffLoginAccountWindow, failureLimit: staffLoginAccountFailureLimit,
			concurrencyLimit: staffLoginAccountConcurrency, resetFailuresOnSuccess: true,
			hardFailureLimit: true,
		},
	}
	switch factor {
	case staffLoginFactorTOTP, staffLoginFactorRecovery:
		methodKey := loginRateKey{
			value: "account-method:" + string(factor) + ":" +
				rateKeyDigest("account-method\x00"+string(factor)+"\x00"+normalizedEmail),
			policy: loginRatePolicy{
				window: staffLoginGlobalAccountWindow,
				// This is a separate per-method counter. The shared MFA account
				// bucket below is the only second-factor hard limit.
				failureLimit:           staffLoginGlobalFailureLimit + 1,
				concurrencyLimit:       staffLoginGlobalAccountConcurrency,
				resetFailuresOnSuccess: true,
			},
		}
		globalMFAKey := loginRateKey{
			value: "account-global:mfa:" + rateKeyDigest("account-global\x00mfa\x00"+normalizedEmail),
			policy: loginRatePolicy{
				window: staffLoginGlobalAccountWindow, failureLimit: staffLoginGlobalFailureLimit,
				concurrencyLimit: staffLoginGlobalAccountConcurrency, resetFailuresOnSuccess: true,
				accountGlobal: true, hardFailureLimit: true,
			},
		}
		return []loginRateKey{ipKey, accountIPKey, methodKey, globalMFAKey}
	default:
		globalPasswordKey := loginRateKey{
			value: "account-global:password:" + rateKeyDigest("account-global\x00password\x00"+normalizedEmail),
			policy: loginRatePolicy{
				window: staffLoginGlobalAccountWindow, failureLimit: staffLoginGlobalFailureLimit,
				concurrencyLimit: staffLoginGlobalAccountConcurrency, resetFailuresOnSuccess: true,
				accountGlobal: true,
			},
		}
		return []loginRateKey{ipKey, accountIPKey, globalPasswordKey}
	}
}

func staffLoginHasAccountIdentity(email string) bool {
	email = strings.TrimSpace(email)
	return email != "" && len(email) <= 254
}

func rateKeyDigest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

func (l *staffLoginLimiter) entryFor(key loginRateKey, now time.Time) *loginRateEntry {
	if element, exists := l.entries[key.value]; exists {
		entry := element.Value.(*loginRateEntry)
		if !now.Before(entry.windowStarted.Add(entry.policy.window)) {
			entry.failures = 0
			entry.windowStarted = now
		}
		entry.lastSeen = now
		l.lru.MoveToFront(element)
		return entry
	}

	if l.maxEntries < 2 {
		l.maxEntries = 2
	}
	for len(l.entries) >= l.maxEntries {
		if !l.evictOldestIdle() {
			return nil
		}
	}
	entry := &loginRateEntry{
		key: key.value, policy: key.policy,
		windowStarted: now, lastSeen: now,
	}
	l.entries[key.value] = l.lru.PushFront(entry)
	return entry
}

func (l *staffLoginLimiter) retryIfBlocked(entry *loginRateEntry, now time.Time) time.Duration {
	if !entry.blockedUntil.IsZero() {
		if now.Before(entry.blockedUntil) {
			return entry.blockedUntil.Sub(now)
		}
		entry.blockedUntil = time.Time{}
	}
	if entry.policy.hardFailureLimit && entry.failures >= entry.policy.failureLimit {
		remaining := entry.windowStarted.Add(entry.policy.window).Sub(now)
		if remaining > 0 {
			return remaining
		}
	}
	if entry.inFlight >= entry.policy.concurrencyLimit {
		return staffLoginConcurrentRetryDelay
	}
	return 0
}

func (l *staffLoginLimiter) evictOldestIdle() bool {
	for element := l.lru.Back(); element != nil; element = element.Prev() {
		entry := element.Value.(*loginRateEntry)
		if entry.inFlight != 0 {
			continue
		}
		delete(l.entries, entry.key)
		l.lru.Remove(element)
		return true
	}
	return false
}

type trustedProxyCIDRsContextKey struct{}

// WithTrustedProxyCIDRs configures the immediate proxy peers allowed to supply
// X-Real-IP. An empty list is safe: forwarded headers are ignored entirely.
func WithTrustedProxyCIDRs(next http.Handler, trustedProxyCIDRs []*net.IPNet) http.Handler {
	trusted := make([]*net.IPNet, 0, len(trustedProxyCIDRs))
	for _, network := range trustedProxyCIDRs {
		if network == nil {
			continue
		}
		trusted = append(trusted, &net.IPNet{
			IP:   append(net.IP(nil), network.IP...),
			Mask: append(net.IPMask(nil), network.Mask...),
		})
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := context.WithValue(r.Context(), trustedProxyCIDRsContextKey{}, trusted)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// loginClientIP trusts X-Real-IP only when RemoteAddr belongs to an explicitly
// configured immediate reverse proxy. X-Forwarded-For is deliberately ignored.
func loginClientIP(r *http.Request) string {
	remoteIP := parseRemoteAddressIP(r.RemoteAddr)
	if remoteIP == nil {
		return "unknown"
	}

	trustedProxyCIDRs, _ := r.Context().Value(trustedProxyCIDRsContextKey{}).([]*net.IPNet)
	for _, network := range trustedProxyCIDRs {
		if network == nil || !network.Contains(remoteIP) {
			continue
		}
		if forwarded := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); forwarded != nil {
			return forwarded.String()
		}
		break
	}

	return remoteIP.String()
}

func parseRemoteAddressIP(remoteAddr string) net.IP {
	remoteAddr = strings.TrimSpace(remoteAddr)
	if remoteAddr == "" {
		return nil
	}

	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = strings.Trim(remoteAddr, "[]")
	}
	// Zone identifiers are local interface metadata, not part of an IP address.
	host, _, _ = strings.Cut(host, "%")
	return net.ParseIP(host)
}

func formatRetryAfter(wait time.Duration) string {
	seconds := int(wait / time.Second)
	if wait%time.Second != 0 {
		seconds++
	}
	if seconds < 1 {
		seconds = 1
	}
	return strconv.Itoa(seconds)
}

func (l *staffLoginLimiter) Begin(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginPasswordAuthentication(ctx, clientIP, email)
}

func (l *staffLoginLimiter) BeginAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginPasswordAuthentication(ctx, clientIP, email)
}

func (l *staffLoginLimiter) BeginPasswordAuthentication(
	_ context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	finish, retryAfter, allowed := l.beginPasswordAuthentication(clientIP, email)
	if !allowed {
		return nil, retryAfter, false, nil
	}
	return func(outcome StaffLoginAttemptOutcome) error { finish(outcome); return nil }, retryAfter, true, nil
}

func (l *staffLoginLimiter) BeginMFAAuthentication(
	ctx context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginTOTPAuthentication(ctx, clientIP, email)
}

func (l *staffLoginLimiter) BeginTOTPAuthentication(
	_ context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	finish, retryAfter, allowed := l.beginTOTPAuthentication(clientIP, email)
	if !allowed {
		return nil, retryAfter, false, nil
	}
	return func(outcome StaffLoginAttemptOutcome) error { finish(outcome); return nil }, retryAfter, true, nil
}

func (l *staffLoginLimiter) BeginRecoveryCodeAuthentication(
	_ context.Context, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	finish, retryAfter, allowed := l.beginRecoveryCodeAuthentication(clientIP, email)
	if !allowed {
		return nil, retryAfter, false, nil
	}
	return func(outcome StaffLoginAttemptOutcome) error { finish(outcome); return nil }, retryAfter, true, nil
}

func (l *staffLoginLimiter) BeginMFAIPOnly(
	ctx context.Context, clientIP string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return l.BeginTOTPAuthentication(ctx, clientIP, "")
}

func (l *staffLoginLimiter) BeginMFAAccountAuthentication(
	_ context.Context, clientIP, email string, recoveryCode bool,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	if !staffLoginHasAccountIdentity(email) {
		return nil, 0, false, nil
	}
	factor := staffLoginFactorTOTP
	if recoveryCode {
		factor = staffLoginFactorRecovery
	}
	finish, retryAfter, allowed := l.beginWithFactorScope(clientIP, email, factor, false)
	if !allowed {
		return nil, retryAfter, false, nil
	}
	return func(outcome StaffLoginAttemptOutcome) error { finish(outcome); return nil }, retryAfter, true, nil
}

func (l *staffLoginLimiter) RecordSuccessfulLogin(
	_ context.Context, clientIP, email string,
) error {
	if l == nil {
		return nil
	}
	factorKeys := [][]loginRateKey{
		loginRateKeysForFactor(clientIP, email, staffLoginFactorPassword),
		loginRateKeysForFactor(clientIP, email, staffLoginFactorTOTP),
		loginRateKeysForFactor(clientIP, email, staffLoginFactorRecovery),
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	seen := make(map[string]struct{}, 6)
	// Keep the IP-wide bucket intact. A successful full authentication clears
	// the shared account/IP bucket, the password count, both method-specific MFA
	// counts and the common account-global MFA count.
	for _, keys := range factorKeys {
		for _, key := range keys[1:] {
			if _, duplicate := seen[key.value]; duplicate {
				continue
			}
			seen[key.value] = struct{}{}
			element, exists := l.entries[key.value]
			if !exists {
				continue
			}
			entry := element.Value.(*loginRateEntry)
			entry.failures = 0
			entry.windowStarted = now
			entry.blockedUntil = time.Time{}
			entry.lastSeen = now
			l.lru.MoveToFront(element)
		}
	}
	return nil
}

func (l *staffLoginLimiter) Ping(context.Context) error { return nil }

type staffAuthenticationRateLimiter interface {
	BeginAuthentication(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
}

type staffFactorAuthenticationRateLimiter interface {
	BeginPasswordAuthentication(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
	BeginTOTPAuthentication(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
	BeginRecoveryCodeAuthentication(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error)
}

func beginStaffPasswordAuthenticationAttempt(
	ctx context.Context, limiter StaffLoginRateLimiter, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	if factorLimiter, ok := limiter.(staffFactorAuthenticationRateLimiter); ok {
		return factorLimiter.BeginPasswordAuthentication(ctx, clientIP, email)
	}
	if authLimiter, ok := limiter.(staffAuthenticationRateLimiter); ok {
		return authLimiter.BeginAuthentication(ctx, clientIP, email)
	}
	return limiter.Begin(ctx, clientIP, email)
}

func beginStaffMFAAuthenticationAttempt(
	ctx context.Context, limiter StaffLoginRateLimiter, clientIP, email string, recoveryCode bool,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	if factorLimiter, ok := limiter.(staffFactorAuthenticationRateLimiter); ok {
		if recoveryCode {
			return factorLimiter.BeginRecoveryCodeAuthentication(ctx, clientIP, email)
		}
		return factorLimiter.BeginTOTPAuthentication(ctx, clientIP, email)
	}
	if authLimiter, ok := limiter.(staffAuthenticationRateLimiter); ok {
		return authLimiter.BeginAuthentication(ctx, clientIP, email)
	}
	return limiter.Begin(ctx, clientIP, email)
}

// Compatibility helper for code paths that still use the password-oriented limiter.
func beginStaffAuthenticationAttempt(
	ctx context.Context, limiter StaffLoginRateLimiter, clientIP, email string,
) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error) {
	return beginStaffPasswordAuthenticationAttempt(ctx, limiter, clientIP, email)
}

func waitForStaffAuthenticationDelay(ctx context.Context, delay time.Duration) bool {
	if delay <= 0 {
		return true
	}
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
