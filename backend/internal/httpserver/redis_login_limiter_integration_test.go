package httpserver

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func integrationRedisClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := strings.TrimSpace(os.Getenv("TEST_REDIS_ADDR"))
	if addr == "" {
		t.Skip("TEST_REDIS_ADDR is not set; skipping Redis integration test")
	}
	client := redis.NewClient(&redis.Options{
		Addr: addr, Password: os.Getenv("TEST_REDIS_PASSWORD"), DB: 0,
		DialTimeout: 2 * time.Second, ReadTimeout: 2 * time.Second, WriteTimeout: 2 * time.Second,
		MaxRetries: -1, PoolSize: 4,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		client.Close()
		t.Fatalf("ping test Redis: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}
func uniqueLimiterIdentity(t *testing.T) (string, string) {
	t.Helper()
	nonce := uint64(time.Now().UnixNano())
	ip := fmt.Sprintf("127.0.%d.%d", byte(nonce>>8), byte(nonce))
	email := fmt.Sprintf("test-%d-%s@example.test", nonce, strings.ReplaceAll(t.Name(), "/", "-"))
	return ip, email
}
func TestRedisStaffLoginLimiterSharesFailureCountsAcrossClients(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		finish, _, allowed, err := limiterA.Begin(ctx, ip, email)
		if err != nil || !allowed {
			t.Fatalf("attempt %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("attempt %d finish: %v", attempt+1, err)
		}
	}
	_, wait, allowed, err := limiterB.Begin(ctx, ip, email)
	if err != nil || allowed || wait <= 0 {
		t.Fatalf("separate client should observe shared block: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}
func TestRedisStaffLoginLimiterBlocksDistributedAttemptsAcrossIPs(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		ip := fmt.Sprintf("192.0.2.%d", attempt+1)
		finish, _, allowed, err := limiterA.BeginTOTPAuthentication(ctx, ip, email)
		if err != nil || !allowed {
			t.Fatalf("distributed MFA attempt %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("distributed attempt %d finish: %v", attempt+1, err)
		}
	}
	_, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "198.51.100.45", email)
	if err != nil || allowed || wait <= 0 {
		t.Fatalf("different IP should observe global account block: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestRedisStaffLoginLimiterAuthenticationEnforcesFixedGlobalCooldown(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		ip := fmt.Sprintf("distributed-source-%d", attempt+1)
		finish, delay, allowed, err := limiterA.BeginTOTPAuthentication(ctx, ip, email)
		wantDelay := staffLoginGlobalProgressiveDelay(attempt)
		if err != nil || !allowed || delay != wantDelay {
			t.Fatalf("distributed authentication attempt %d: allowed=%v delay=%s want=%s err=%v",
				attempt+1, allowed, delay, wantDelay, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish distributed authentication attempt %d: %v", attempt+1, err)
		}
	}

	_, firstWait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "legitimate-owner-source", email)
	if err != nil || allowed || firstWait <= 0 || firstWait > staffLoginGlobalAccountBlockDuration {
		t.Fatalf("global threshold must enforce a fixed cooldown: allowed=%v wait=%s err=%v", allowed, firstWait, err)
	}

	time.Sleep(40 * time.Millisecond)
	_, secondWait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "another-source", email)
	if err != nil || allowed || secondWait <= 0 || secondWait >= firstWait {
		t.Fatalf("blocked request must not extend cooldown: allowed=%v wait=%s first_wait=%s err=%v", allowed, secondWait, firstWait, err)
	}
}

func TestRedisStaffLoginLimiterRejectsGlobalConcurrencyOverflowAcrossClients(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	finishers := make([]func(StaffLoginAttemptOutcome) error, 0, staffLoginGlobalAccountConcurrency)
	for attempt := 0; attempt < staffLoginGlobalAccountConcurrency; attempt++ {
		limiter := limiterA
		if attempt%2 == 1 {
			limiter = limiterB
		}
		ip := fmt.Sprintf("parallel-source-%d", attempt+1)
		finish, delay, allowed, err := limiter.BeginTOTPAuthentication(ctx, ip, email)
		if err != nil || !allowed || delay != 0 {
			t.Fatalf("global concurrency slot %d: allowed=%v delay=%s err=%v",
				attempt+1, allowed, delay, err)
		}
		finishers = append(finishers, finish)
	}

	_, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "parallel-overflow-source", email)
	if err != nil || allowed || wait <= 0 {
		t.Fatalf("global concurrency overflow must be rejected across clients: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	for _, finish := range finishers {
		if err := finish(LoginOutcomeNeutral); err != nil {
			t.Fatalf("release cross-instance global reservation: %v", err)
		}
	}
	finish, _, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "after-release-source", email)
	if err != nil || !allowed {
		t.Fatalf("released global slot should be reusable: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}

func TestRedisStaffLoginLimiterAuthenticationReservationsAreSharedAndAtomic(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	finishA, _, allowed, err := limiterA.BeginAuthentication(ctx, ip, email)
	if err != nil || !allowed {
		t.Fatalf("first authentication reservation: allowed=%v err=%v", allowed, err)
	}
	finishB, _, allowed, err := limiterB.BeginAuthentication(ctx, ip, email)
	if err != nil || !allowed {
		_ = finishA(LoginOutcomeNeutral)
		t.Fatalf("second authentication reservation: allowed=%v err=%v", allowed, err)
	}
	_, wait, allowed, err := limiterB.BeginAuthentication(ctx, ip, email)
	if err != nil || allowed || wait <= 0 {
		_ = finishA(LoginOutcomeNeutral)
		_ = finishB(LoginOutcomeNeutral)
		t.Fatalf("third shared reservation should be blocked: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if err := finishA(LoginOutcomeNeutral); err != nil {
		t.Fatalf("release first authentication reservation: %v", err)
	}
	if err := finishB(LoginOutcomeNeutral); err != nil {
		t.Fatalf("release second authentication reservation: %v", err)
	}
}

func TestRedisStaffLoginLimiterSharesConcurrencyReservations(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	finishA, _, allowed, err := limiterA.Begin(ctx, ip, email)
	if err != nil || !allowed {
		t.Fatalf("first reservation: allowed=%v err=%v", allowed, err)
	}
	finishB, _, allowed, err := limiterB.Begin(ctx, ip, email)
	if err != nil || !allowed {
		_ = finishA(LoginOutcomeNeutral)
		t.Fatalf("second reservation: allowed=%v err=%v", allowed, err)
	}
	_, wait, allowed, err := limiterB.Begin(ctx, ip, email)
	if err != nil || allowed || wait <= 0 {
		_ = finishA(LoginOutcomeNeutral)
		_ = finishB(LoginOutcomeNeutral)
		t.Fatalf("third reservation should be blocked: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if err := finishA(LoginOutcomeNeutral); err != nil {
		t.Fatalf("release first reservation: %v", err)
	}
	finishC, _, allowed, err := limiterB.Begin(ctx, ip, email)
	if err != nil || !allowed {
		_ = finishB(LoginOutcomeNeutral)
		t.Fatalf("reservation should succeed after release: allowed=%v err=%v", allowed, err)
	}
	if err := finishB(LoginOutcomeNeutral); err != nil {
		t.Fatalf("release second reservation: %v", err)
	}
	if err := finishC(LoginOutcomeNeutral); err != nil {
		t.Fatalf("release third reservation: %v", err)
	}
}
func TestRedisLoginKeysDoNotExposeIPOrEmail(t *testing.T) {
	t.Parallel()
	ip, email := "203.0.113.123", "private-admin@example.test"
	for _, key := range redisLoginKeys(ip, email) {
		if strings.Contains(key, ip) || strings.Contains(key, email) {
			t.Fatalf("Redis key contains identifying data: %q", key)
		}
	}
}

func TestRedisLimiterFailsClosedWhenRedisIsUnavailable(t *testing.T) {
	t.Parallel()
	client := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond,
		ReadTimeout: 50 * time.Millisecond, WriteTimeout: 50 * time.Millisecond,
		MaxRetries: -1,
	})
	defer client.Close()
	limiter := NewRedisStaffLoginLimiter(client)
	api := &fakeStaffAuthAPI{loginErr: nil}
	handler := NewHandlerWithStaffAuthAndLoginLimiter(fakePinger{}, testLogger(), nil, api, limiter, true)
	request := httptest.NewRequest(http.MethodPost, "https://admin.example.test/api/v1/staff/auth/login",
		strings.NewReader(`{"email":"admin@example.test","password":"some-long-password"}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Origin", "https://admin.example.test")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want %d; body=%s", recorder.Code, http.StatusServiceUnavailable, recorder.Body.String())
	}
	if api.loginCalls != 0 {
		t.Fatalf("authentication service called %d times while Redis was unavailable", api.loginCalls)
	}
}

func TestRedisStaffLoginLimiterSuccessfulMFAResetsAccountBuckets(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		finish, _, allowed, err := limiterA.Begin(ctx, ip, email)
		if err != nil || !allowed {
			t.Fatalf("failed attempt %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("failed attempt %d finish: %v", attempt+1, err)
		}
	}
	if _, _, allowed, err := limiterB.Begin(ctx, ip, email); err != nil || allowed {
		t.Fatalf("account should be blocked before a successful MFA: allowed=%v err=%v", allowed, err)
	}
	if err := limiterA.RecordSuccessfulLogin(ctx, ip, email); err != nil {
		t.Fatalf("record successful MFA: %v", err)
	}
	finish, _, allowed, err := limiterB.Begin(ctx, ip, email)
	if err != nil || !allowed {
		t.Fatalf("successful MFA should clear shared account limits: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}

func TestRedisStaffLoginLimiterRecordsFailureAfterInflightReservationExpires(t *testing.T) {
	t.Parallel()
	client := integrationRedisClient(t)
	limiter := NewRedisStaffLoginLimiter(client)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginAccountFailureLimit; attempt++ {
		finish, _, allowed, err := limiter.Begin(ctx, ip, email)
		if err != nil || !allowed {
			t.Fatalf("attempt %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		keys := redisLoginKeys(ip, email)
		if err := client.Del(ctx, keys[3], keys[4], keys[5]).Err(); err != nil {
			t.Fatalf("simulate expired in-flight reservation: %v", err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("attempt %d failure must still be recorded after reservation expiry: %v", attempt+1, err)
		}
	}
	value, err := client.Get(ctx, redisLoginKeys(ip, email)[1]).Int()
	if err != nil || value != staffLoginAccountFailureLimit {
		t.Fatalf("account/IP failure count = %d, err=%v; want %d", value, err, staffLoginAccountFailureLimit)
	}
}

func TestRedisStaffLoginLimiterConcurrentRequestsRespectGlobalReservationLimit(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	const requests = 24
	type attemptResult struct {
		finish  func(StaffLoginAttemptOutcome) error
		allowed bool
		err     error
	}
	start := make(chan struct{})
	results := make(chan attemptResult, requests)
	for attempt := 0; attempt < requests; attempt++ {
		go func(attempt int) {
			<-start
			limiter := limiterA
			if attempt%2 == 1 {
				limiter = limiterB
			}
			finish, _, allowed, err := limiter.BeginAuthentication(
				ctx, fmt.Sprintf("parallel-source-%d", attempt+1), email,
			)
			results <- attemptResult{finish: finish, allowed: allowed, err: err}
		}(attempt)
	}
	close(start)

	allowedCount := 0
	finishers := make([]func(StaffLoginAttemptOutcome) error, 0, staffLoginGlobalAccountConcurrency)
	for attempt := 0; attempt < requests; attempt++ {
		attemptResult := <-results
		if attemptResult.err != nil {
			t.Fatalf("concurrent begin %d returned error: %v", attempt+1, attemptResult.err)
		}
		if attemptResult.allowed {
			allowedCount++
			finishers = append(finishers, attemptResult.finish)
		}
	}
	if allowedCount > staffLoginGlobalAccountConcurrency {
		t.Fatalf("concurrent requests reserved %d global slots; maximum is %d",
			allowedCount, staffLoginGlobalAccountConcurrency)
	}
	if allowedCount != staffLoginGlobalAccountConcurrency {
		t.Fatalf("concurrent requests reserved %d global slots; expected %d available slots",
			allowedCount, staffLoginGlobalAccountConcurrency)
	}
	for _, finish := range finishers {
		if err := finish(LoginOutcomeNeutral); err != nil {
			t.Fatalf("release concurrent global reservation: %v", err)
		}
	}
}

func TestRedisStaffLoginLimiterSuccessfulLoginClearsGlobalCooldown(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed, err := limiterA.BeginTOTPAuthentication(ctx, fmt.Sprintf("reset-source-%d", attempt+1), email)
		if err != nil || !allowed {
			t.Fatalf("failure attempt %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("failure attempt %d finish: %v", attempt+1, err)
		}
	}
	if _, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "blocked-before-reset", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("global cooldown should be active before success: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if err := limiterA.RecordSuccessfulLogin(ctx, "owner-after-success", email); err != nil {
		t.Fatalf("record successful login: %v", err)
	}
	finish, _, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "owner-after-success", email)
	if err != nil || !allowed {
		t.Fatalf("success should clear account cooldown: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}

func TestRedisStaffLoginLimiterCountsOutstandingReservationsAgainstGlobalFailureLimit(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginGlobalFailureLimit-1; attempt++ {
		finish, _, allowed, err := limiterA.BeginTOTPAuthentication(
			ctx, fmt.Sprintf("reserved-budget-source-%d", attempt+1), email,
		)
		if err != nil || !allowed {
			t.Fatalf("failure %d begin: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("failure %d finish: %v", attempt+1, err)
		}
	}

	finish, _, allowed, err := limiterA.BeginTOTPAuthentication(ctx, "last-budget-source", email)
	if err != nil || !allowed {
		t.Fatalf("final available global attempt: allowed=%v err=%v", allowed, err)
	}
	if _, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "parallel-overflow-source", email); err != nil || allowed || wait <= 0 {
		_ = finish(LoginOutcomeNeutral)
		t.Fatalf("parallel request passed the reserved global budget: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if err := finish(LoginOutcomeFailure); err != nil {
		t.Fatalf("finish final reserved failure: %v", err)
	}
	if _, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "after-threshold-source", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("global cooldown did not start after final reserved failure: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestRedisStaffLoginLimiterSeparatesPasswordAndSharesSecondFactorBudget(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	// Exhaust the password bucket from distributed source IPs. Neither second
	// factor method may inherit a password-only global lockout.
	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed, err := limiterA.BeginPasswordAuthentication(
			ctx, fmt.Sprintf("192.0.2.%d", attempt+1), email,
		)
		if err != nil || !allowed {
			t.Fatalf("password failure %d: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish password failure %d: %v", attempt+1, err)
		}
	}
	for name, begin := range map[string]func(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error){
		"TOTP":         limiterB.BeginTOTPAuthentication,
		"RecoveryCode": limiterB.BeginRecoveryCodeAuthentication,
	} {
		finish, _, allowed, err := begin(ctx, name+"-source", email)
		if err != nil || !allowed {
			t.Fatalf("%s was blocked by password-only failures: allowed=%v err=%v", name, allowed, err)
		}
		if err := finish(LoginOutcomeNeutral); err != nil {
			t.Fatalf("finish independent %s reservation: %v", name, err)
		}
	}
}

func TestRedisStaffLoginLimiterTracksTOTPAndRecoverySeparatelyButBlocksThemTogether(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	for attempt := 0; attempt < 12; attempt++ {
		finish, delay, allowed, err := limiterA.BeginTOTPAuthentication(
			ctx, fmt.Sprintf("203.0.113.%d", attempt+1), email,
		)
		if err != nil || !allowed || delay != staffLoginGlobalProgressiveDelay(attempt) {
			t.Fatalf("TOTP failure %d: allowed=%v delay=%s err=%v",
				attempt+1, allowed, delay, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish TOTP failure %d: %v", attempt+1, err)
		}
	}
	for attempt := 0; attempt < 8; attempt++ {
		finish, delay, allowed, err := limiterB.BeginRecoveryCodeAuthentication(
			ctx, fmt.Sprintf("198.51.100.%d", attempt+1), email,
		)
		wantDelay := staffLoginGlobalProgressiveDelay(12 + attempt)
		if err != nil || !allowed || delay != wantDelay {
			t.Fatalf("Recovery Code failure %d: allowed=%v delay=%s want=%s err=%v",
				attempt+1, allowed, delay, wantDelay, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish Recovery Code failure %d: %v", attempt+1, err)
		}
	}

	totpKeys := redisLoginKeysForFactor("inspection-ip", email, staffLoginFactorTOTP)
	recoveryKeys := redisLoginKeysForFactor("inspection-ip", email, staffLoginFactorRecovery)
	totpMethodFailures, err := clientA.Get(ctx, totpKeys[2]).Int()
	if err != nil || totpMethodFailures != 12 {
		t.Fatalf("TOTP method failures = %d, err=%v; want 12", totpMethodFailures, err)
	}
	recoveryMethodFailures, err := clientA.Get(ctx, recoveryKeys[2]).Int()
	if err != nil || recoveryMethodFailures != 8 {
		t.Fatalf("Recovery Code method failures = %d, err=%v; want 8", recoveryMethodFailures, err)
	}
	sharedMFAFailures, err := clientA.Get(ctx, totpKeys[7]).Int()
	if err != nil || sharedMFAFailures != staffLoginGlobalFailureLimit {
		t.Fatalf("shared MFA account failures = %d, err=%v; want %d",
			sharedMFAFailures, err, staffLoginGlobalFailureLimit)
	}
	if totpKeys[7] != recoveryKeys[7] || totpKeys[9] != recoveryKeys[9] {
		t.Fatal("TOTP and Recovery Code do not point to the same shared MFA counter and cooldown")
	}

	if _, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "another-totp-source", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("TOTP bypassed shared MFA cooldown: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if _, wait, allowed, err := limiterB.BeginRecoveryCodeAuthentication(ctx, "another-recovery-source", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("Recovery Code bypassed shared MFA cooldown: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	finish, _, allowed, err := limiterB.BeginPasswordAuthentication(ctx, "password-remains-available", email)
	if err != nil || !allowed {
		t.Fatalf("MFA failures incorrectly blocked the independent password bucket: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}

func TestRedisStaffLoginLimiterIdentitylessMFAUsesOnlyIPBucket(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		finish, _, allowed, err := limiterA.BeginTOTPAuthentication(
			ctx, fmt.Sprintf("mfa-known-source-%d", attempt+1), email,
		)
		if err != nil || !allowed {
			t.Fatalf("known-account MFA failure %d: allowed=%v err=%v", attempt+1, allowed, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish known-account MFA failure %d: %v", attempt+1, err)
		}
	}

	finish, _, allowed, err := limiterB.BeginRecoveryCodeAuthentication(ctx, "198.51.100.222", "")
	if err != nil || !allowed {
		t.Fatalf("unknown/expired challenge should still use the IP-only bucket: allowed=%v err=%v", allowed, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatalf("finish IP-only challenge reservation: %v", err)
	}
	if _, wait, allowed, err := limiterB.BeginRecoveryCodeAuthentication(ctx, "198.51.100.223", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("identityless challenge bypassed or changed the real account bucket: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
}

func TestRedisStaffLoginLimiterSuccessfulLoginClearsPasswordTOTPAndRecoveryBuckets(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	for attempt := 0; attempt < 40; attempt++ {
		passwordFinish, delay, passwordAllowed, err := limiterA.BeginPasswordAuthentication(
			ctx, fmt.Sprintf("192.0.2.%d", attempt+1), email,
		)
		wantDelay := staffLoginGlobalPasswordProgressiveDelay(attempt)
		if err != nil || !passwordAllowed || delay != wantDelay {
			t.Fatalf("password failure %d begin: allowed=%v delay=%s want=%s err=%v",
				attempt+1, passwordAllowed, delay, wantDelay, err)
		}
		if err := passwordFinish(LoginOutcomeFailure); err != nil {
			t.Fatalf("password failure %d finish: %v", attempt+1, err)
		}
	}
	for attempt := 0; attempt < staffLoginGlobalFailureLimit/2; attempt++ {
		totpFinish, _, totpAllowed, err := limiterA.BeginTOTPAuthentication(
			ctx, fmt.Sprintf("198.51.100.%d", attempt+1), email,
		)
		if err != nil || !totpAllowed {
			t.Fatalf("TOTP failure %d begin: allowed=%v err=%v", attempt+1, totpAllowed, err)
		}
		if err := totpFinish(LoginOutcomeFailure); err != nil {
			t.Fatalf("TOTP failure %d finish: %v", attempt+1, err)
		}
		recoveryFinish, _, recoveryAllowed, err := limiterB.BeginRecoveryCodeAuthentication(
			ctx, fmt.Sprintf("203.0.113.%d", attempt+1), email,
		)
		if err != nil || !recoveryAllowed {
			t.Fatalf("Recovery Code failure %d begin: allowed=%v err=%v", attempt+1, recoveryAllowed, err)
		}
		if err := recoveryFinish(LoginOutcomeFailure); err != nil {
			t.Fatalf("Recovery Code failure %d finish: %v", attempt+1, err)
		}
	}

	passwordFinish, passwordDelay, passwordAllowed, passwordErr := limiterB.BeginPasswordAuthentication(
		ctx, "before-success", email,
	)
	if passwordErr != nil || !passwordAllowed || passwordDelay != 5*time.Second {
		t.Fatalf("password bucket should be throttled but not locked before success: allowed=%v delay=%s err=%v",
			passwordAllowed, passwordDelay, passwordErr)
	}
	if err := passwordFinish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
	if _, wait, allowed, err := limiterB.BeginTOTPAuthentication(ctx, "blocked-totp-source", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("TOTP bucket should be blocked before success: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if _, wait, allowed, err := limiterB.BeginRecoveryCodeAuthentication(ctx, "blocked-recovery-source", email); err != nil || allowed || wait <= 0 {
		t.Fatalf("Recovery Code bucket should be blocked before success: allowed=%v wait=%s err=%v", allowed, wait, err)
	}
	if err := limiterA.RecordSuccessfulLogin(ctx, "owner-source", email); err != nil {
		t.Fatalf("record successful full authentication: %v", err)
	}

	for name, begin := range map[string]func(context.Context, string, string) (func(StaffLoginAttemptOutcome) error, time.Duration, bool, error){
		"password":     limiterB.BeginPasswordAuthentication,
		"TOTP":         limiterB.BeginTOTPAuthentication,
		"RecoveryCode": limiterB.BeginRecoveryCodeAuthentication,
	} {
		finish, _, allowed, err := begin(ctx, "owner-"+name, email)
		if err != nil || !allowed {
			t.Fatalf("%s bucket was not cleared after successful full authentication: allowed=%v err=%v", name, allowed, err)
		}
		if err := finish(LoginOutcomeNeutral); err != nil {
			t.Fatalf("finish %s reservation: %v", name, err)
		}
	}
}

func TestRedisLoginKeysSeparatePasswordTOTPAndRecoveryButShareMFAKeys(t *testing.T) {
	t.Parallel()
	ip, email := "203.0.113.123", "private-admin@example.test"
	passwordKeys := redisLoginKeysForFactor(ip, email, staffLoginFactorPassword)
	totpKeys := redisLoginKeysForFactor(ip, email, staffLoginFactorTOTP)
	recoveryKeys := redisLoginKeysForFactor(ip, email, staffLoginFactorRecovery)

	for _, keys := range [][]string{passwordKeys, totpKeys, recoveryKeys} {
		if keys[0] != redisLoginKeysForFactor(ip, email, staffLoginFactorPassword)[0] {
			t.Fatal("IP bucket should remain shared across authentication factors")
		}
	}
	if passwordKeys[2] == totpKeys[2] || passwordKeys[2] == recoveryKeys[2] || totpKeys[2] == recoveryKeys[2] {
		t.Fatal("password, TOTP and Recovery Code method-specific counters must be distinct")
	}
	for _, index := range []int{7, 8, 9} {
		if totpKeys[index] != recoveryKeys[index] || totpKeys[index] != passwordKeys[index] {
			t.Fatalf("shared MFA key %d is not stable across factors", index)
		}
	}
	for _, keys := range [][]string{passwordKeys, totpKeys, recoveryKeys} {
		for _, key := range keys {
			if strings.Contains(key, ip) || strings.Contains(key, email) {
				t.Fatalf("Redis key contains identifying data: %q", key)
			}
		}
	}
}

func TestRedisPasswordFailuresAreProgressivelyThrottledButNeverAccountLocked(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	_, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	for attempt := 0; attempt < 40; attempt++ {
		finish, delay, allowed, err := limiterA.BeginPasswordAuthentication(
			ctx, fmt.Sprintf("distributed-password-source-%d", attempt+1), email,
		)
		wantDelay := staffLoginGlobalPasswordProgressiveDelay(attempt)
		if err != nil || !allowed || delay != wantDelay {
			t.Fatalf("password failure %d: allowed=%v delay=%s want=%s err=%v",
				attempt+1, allowed, delay, wantDelay, err)
		}
		if err := finish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish password failure %d: %v", attempt+1, err)
		}
	}

	finish, delay, allowed, err := limiterB.BeginPasswordAuthentication(ctx, "legitimate-owner-password", email)
	if err != nil || !allowed || delay != 5*time.Second {
		t.Fatalf("password account must remain usable with a capped delay: allowed=%v delay=%s err=%v",
			allowed, delay, err)
	}
	if err := finish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}

	// Password attempts do not consume or lock the independent MFA budget.
	mfaFinish, _, mfaAllowed, err := limiterB.BeginTOTPAuthentication(ctx, "legitimate-owner-mfa", email)
	if err != nil || !mfaAllowed {
		t.Fatalf("password failures blocked independent MFA: allowed=%v err=%v", mfaAllowed, err)
	}
	if err := mfaFinish(LoginOutcomeNeutral); err != nil {
		t.Fatal(err)
	}
}

func TestRedisStaffLoginLimiterStagedMFAChargesIPExactlyOnce(t *testing.T) {
	t.Parallel()
	client := integrationRedisClient(t)
	limiter := NewRedisStaffLoginLimiter(client)
	ip, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()

	ipFinish, _, allowed, err := limiter.BeginMFAIPOnly(ctx, ip)
	if err != nil || !allowed {
		t.Fatalf("preliminary IP reservation: allowed=%v err=%v", allowed, err)
	}
	accountFinish, _, allowed, err := limiter.BeginMFAAccountAuthentication(ctx, ip, email, false)
	if err != nil || !allowed {
		_ = ipFinish(LoginOutcomeNeutral)
		t.Fatalf("account reservation after IP stage: allowed=%v err=%v", allowed, err)
	}
	if err := accountFinish(LoginOutcomeFailure); err != nil {
		t.Fatalf("finish account reservation: %v", err)
	}
	if err := ipFinish(LoginOutcomeFailure); err != nil {
		t.Fatalf("finish IP reservation: %v", err)
	}

	keys := redisLoginKeysForFactor(ip, email, staffLoginFactorTOTP)
	ipFailures, err := client.Get(ctx, keys[0]).Int()
	if err != nil || ipFailures != 1 {
		t.Fatalf("IP failures = %d, err=%v; want exactly 1", ipFailures, err)
	}
	accountIPFailures, err := client.Get(ctx, keys[1]).Int()
	if err != nil || accountIPFailures != 1 {
		t.Fatalf("account/IP failures = %d, err=%v; want exactly 1", accountIPFailures, err)
	}
	accountGlobalFailures, err := client.Get(ctx, keys[7]).Int()
	if err != nil || accountGlobalFailures != 1 {
		t.Fatalf("account-global MFA failures = %d, err=%v; want exactly 1", accountGlobalFailures, err)
	}
}

func TestRedisStaffLoginLimiterStagedMFAUsesSharedAccountBudgetAcrossIPsAndMethods(t *testing.T) {
	t.Parallel()
	clientA, clientB := integrationRedisClient(t), integrationRedisClient(t)
	limiterA, limiterB := NewRedisStaffLoginLimiter(clientA), NewRedisStaffLoginLimiter(clientB)
	ipSeed, email := uniqueLimiterIdentity(t)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()

	for attempt := 0; attempt < staffLoginGlobalFailureLimit; attempt++ {
		clientIP := fmt.Sprintf("staged-mfa-%s-%d", ipSeed, attempt+1)
		ipFinish, _, ipAllowed, err := limiterA.BeginMFAIPOnly(ctx, clientIP)
		if err != nil || !ipAllowed {
			t.Fatalf("preliminary IP reservation %d: allowed=%v err=%v", attempt+1, ipAllowed, err)
		}
		accountFinish, _, accountAllowed, err := limiterA.BeginMFAAccountAuthentication(
			ctx, clientIP, email, attempt%2 == 1,
		)
		if err != nil || !accountAllowed {
			_ = ipFinish(LoginOutcomeNeutral)
			t.Fatalf("account reservation %d: allowed=%v err=%v", attempt+1, accountAllowed, err)
		}
		if err := accountFinish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish account failure %d: %v", attempt+1, err)
		}
		if err := ipFinish(LoginOutcomeFailure); err != nil {
			t.Fatalf("finish IP failure %d: %v", attempt+1, err)
		}
	}

	// A new IP can still reserve its IP stage, but the shared account MFA
	// cooldown rejects both TOTP and Recovery Code in the account stage.
	for _, recovery := range []bool{false, true} {
		clientIP := "staged-mfa-" + ipSeed + "-after"
		ipFinish, _, ipAllowed, err := limiterB.BeginMFAIPOnly(ctx, clientIP)
		if err != nil || !ipAllowed {
			t.Fatalf("new IP preliminary stage: allowed=%v err=%v", ipAllowed, err)
		}
		if _, wait, accountAllowed, err := limiterB.BeginMFAAccountAuthentication(
			ctx, clientIP, email, recovery,
		); err != nil || accountAllowed || wait <= 0 {
			_ = ipFinish(LoginOutcomeNeutral)
			t.Fatalf("method recovery=%v bypassed shared account cooldown: allowed=%v wait=%s err=%v",
				recovery, accountAllowed, wait, err)
		}
		if err := ipFinish(LoginOutcomeNeutral); err != nil {
			t.Fatalf("release IP-only reservation: %v", err)
		}
	}
}

func TestRedisStaffLoginLimiterStagedMFAFailsClosedWhenRedisIsUnavailable(t *testing.T) {
	t.Parallel()
	client := redis.NewClient(&redis.Options{
		Addr: "127.0.0.1:1", DialTimeout: 50 * time.Millisecond,
		ReadTimeout: 50 * time.Millisecond, WriteTimeout: 50 * time.Millisecond,
		MaxRetries: -1,
	})
	defer client.Close()
	limiter := NewRedisStaffLoginLimiter(client)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, _, allowed, err := limiter.BeginMFAIPOnly(ctx, "192.0.2.40"); err == nil || allowed {
		t.Fatalf("preliminary MFA limiter must fail closed: allowed=%v err=%v", allowed, err)
	}
	if _, _, allowed, err := limiter.BeginMFAAccountAuthentication(
		ctx, "192.0.2.40", "staff@example.test", false,
	); err == nil || allowed {
		t.Fatalf("account MFA limiter must fail closed: allowed=%v err=%v", allowed, err)
	}
}
