package main

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func TestClassifyModule(t *testing.T) {
	got, ok := classifyModule("internal/modules/learning/application/commands")
	if !ok {
		t.Fatal("expected a module package")
	}
	if got.name != "learning" || got.layer != "application" {
		t.Fatalf("unexpected classification: %#v", got)
	}
	if _, ok := classifyModule("internal/service"); ok {
		t.Fatal("legacy package must not be classified as a module")
	}
}

func TestDetectCyclesReportsImportLocation(t *testing.T) {
	graph := map[string][]importEdge{
		"backend/a": {{from: "backend/a", to: "backend/b", file: "a.go", line: 7}},
		"backend/b": {{from: "backend/b", to: "backend/a", file: "b.go", line: 11}},
	}
	violations := detectCycles(graph)
	if len(violations) != 1 {
		t.Fatalf("expected one cycle, got %d", len(violations))
	}
	if violations[0].file != "b.go" || violations[0].line != 11 {
		t.Fatalf("cycle location was not preserved: %#v", violations[0])
	}
	if !strings.Contains(violations[0].reason, "backend/a -> backend/b -> backend/a") {
		t.Fatalf("cycle path is missing: %s", violations[0].reason)
	}
}

func TestDomainCannotImportPlatform(t *testing.T) {
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/modules/learning/domain",
		"internal/platform/postgres",
		"example.test/backend/internal/platform/postgres",
		"internal/modules/learning/domain/model.go",
		19,
	)
	if len(violations) != 1 || !strings.Contains(violations[0].reason, "Platform") {
		t.Fatalf("expected Domain-to-Platform violation, got %#v", violations)
	}
}

func TestLegacyDomainDependencyIsExplicit(t *testing.T) {
	violations := checkLegacyBoundary("internal/domain", "internal/repository")
	if len(violations) != 1 {
		t.Fatalf("expected one legacy boundary violation, got %d", len(violations))
	}
}

func TestLegacyDatabaseFacadeCanUsePlatform(t *testing.T) {
	if !isAdapterPackage("internal/database", modulePackage{}, false) {
		t.Fatal("legacy database compatibility facade must be allowed to wrap Platform")
	}
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/database",
		"internal/platform/postgres",
		"example.test/backend/internal/platform/postgres",
		"internal/database/postgres.go",
		10,
	)
	if len(violations) != 0 {
		t.Fatalf("legacy database facade unexpectedly violates Platform boundary: %#v", violations)
	}
}

func TestLegacyConfigFacadeCanUsePlatform(t *testing.T) {
	if !isAdapterPackage("internal/config", modulePackage{}, false) {
		t.Fatal("legacy config compatibility facade must be allowed to wrap Platform Config")
	}
	violations := checkModularBoundary(
		"example.test/backend",
		"internal/config",
		"internal/platform/config",
		"example.test/backend/internal/platform/config",
		"internal/config/config.go",
		5,
	)
	if len(violations) != 0 {
		t.Fatalf("legacy config facade unexpectedly violates Platform boundary: %#v", violations)
	}
}

func TestValidModuleLayerRejectsUndeclaredLayer(t *testing.T) {
	for _, layer := range []string{"api", "domain", "application", "ports", "adapters"} {
		if !validModuleLayer(layer) {
			t.Errorf("valid module layer %q was rejected", layer)
		}
	}
	for _, layer := range []string{"", "private", "helpers", "shared"} {
		if validModuleLayer(layer) {
			t.Errorf("undeclared module layer %q was accepted", layer)
		}
	}
}

func TestModuleAdaptersUseLegacyPersistenceOnlyThroughLegacyAdapter(t *testing.T) {
	const modulePath = "github.com/Quantum103/Telegramm-Bot/backend"

	tests := []struct {
		name       string
		importer   string
		target     string
		wantReason bool
	}{
		{
			name:       "legacy compatibility adapter may wrap a repository",
			importer:   "internal/modules/mentorship/adapters/legacy",
			target:     "internal/repository",
			wantReason: false,
		},
		{
			name:       "PostgreSQL adapter may not import a legacy repository",
			importer:   "internal/modules/learning/adapters/postgres",
			target:     "internal/repository",
			wantReason: true,
		},
		{
			name:       "module adapter may not import a legacy application service",
			importer:   "internal/modules/analytics/adapters/postgres",
			target:     "internal/service",
			wantReason: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			violations := checkModularBoundary(
				modulePath,
				test.importer,
				test.target,
				modulePath+"/"+test.target,
				"boundary_test.go",
				1,
			)
			found := false
			for _, item := range violations {
				if strings.Contains(item.reason, "adapters/legacy compatibility package") {
					found = true
					break
				}
			}
			if found != test.wantReason {
				t.Fatalf("legacy dependency violation = %v, want %v; violations=%+v",
					found, test.wantReason, violations)
			}
		})
	}
}

func TestCrossModuleAdaptersMayOnlyImportPublicAPI(t *testing.T) {
	const modulePath = "example.test/backend"
	violations := checkModularBoundary(
		modulePath,
		"internal/modules/learning/adapters/postgres",
		"internal/modules/identityaccess/adapters/postgres",
		modulePath+"/internal/modules/identityaccess/adapters/postgres",
		"internal/modules/learning/adapters/postgres/store.go",
		17,
	)
	if len(violations) == 0 {
		t.Fatal("expected cross-module adapter import to be rejected")
	}
	if !strings.Contains(violations[0].reason, "public api") {
		t.Fatalf("unexpected boundary reason: %#v", violations)
	}
}

func TestPersistenceAdapterCannotReceiveSystemPool(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "store.go", `package postgres
func New(runtimePool, systemPool any) {
	_ = runtimePool
	_ = systemPool
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	violations := checkPersistencePoolBoundary(
		"internal/modules/learning/adapters/postgres/store.go", parsed, fset,
	)
	if len(violations) == 0 {
		t.Fatal("expected system pool use in a business adapter to be rejected")
	}
	if !strings.Contains(violations[0].reason, "runtime pool") {
		t.Fatalf("unexpected pool-boundary reason: %#v", violations)
	}
}

func TestPersistenceAdapterAllowsRuntimePool(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "store.go", `package postgres
func New(runtimePool any) {
	_ = runtimePool
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	if violations := checkPersistencePoolBoundary(
		"internal/modules/learning/adapters/postgres/store.go", parsed, fset,
	); len(violations) != 0 {
		t.Fatalf("runtime pool was incorrectly rejected: %#v", violations)
	}
}

func TestStudentRLSBoundaryRequiresAmbientExecutorAndScope(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "student_transaction.go", `package postgres
func run(ctx context.Context) {
	_, _ = platformpostgres.ExecutorFromContext(ctx)
	_, _, _ = platformpostgres.StudentTransactionFromContext(ctx)
	_ = platformpostgres.WithStudentTransaction
	_ = setStudentRLS
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	if violations := checkStudentRLSBoundaries(
		"internal/modules/learning/adapters/postgres/student_transaction.go", parsed, fset,
	); len(violations) != 0 {
		t.Fatalf("valid Student transaction propagation was rejected: %#v", violations)
	}

	parsedWithoutPropagation, err := parser.ParseFile(fset, "student_transaction_bad.go", `package postgres
func run(ctx context.Context) {}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse incomplete test source: %v", err)
	}
	violations := checkStudentRLSBoundaries(
		"internal/modules/learning/adapters/postgres/student_transaction.go", parsedWithoutPropagation, fset,
	)
	if len(violations) == 0 {
		t.Fatal("expected missing Student RLS propagation to be rejected")
	}
}

func TestTransactionCheckerRejectsDirectLifecycleCalls(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "repository.go", `package repository
func (r *repo) save(ctx context.Context) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	defer tx.Rollback(ctx)
	return tx.Commit(ctx)
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	violations := checkTransactionSource(
		"internal/repository/repository.go", parsed, fset,
		map[string]transactionException{}, map[string]bool{},
	)
	if len(violations) != 3 {
		t.Fatalf("expected BeginTx, Rollback and Commit violations, got %#v", violations)
	}
}

func TestTransactionCheckerAcceptsOnlyExactDocumentedException(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "repository.go", `package repository
func (r *repo) save(ctx context.Context) error {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	defer tx.Rollback(ctx)
	return tx.Commit(ctx)
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	key := transactionExceptionKey("internal/repository/repository.go", "(*repo).save")
	exceptions := map[string]transactionException{
		key: {File: "internal/repository/repository.go", Reason: "single aggregate transaction"},
	}
	used := make(map[string]bool)
	if violations := checkTransactionSource(
		"internal/repository/repository.go", parsed, fset, exceptions, used,
	); len(violations) != 0 {
		t.Fatalf("documented exact transaction exception was rejected: %#v", violations)
	}
	if !used[key] {
		t.Fatal("transaction exception was not marked as used")
	}
}

func TestTransactionCheckerDetectsPotentialNestedTransaction(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "repository.go", `package repository
func save(ctx context.Context) error {
	_, _ = platformpostgres.ExecutorFromContext(ctx)
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	defer tx.Rollback(ctx)
	return tx.Commit(ctx)
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	violations := checkTransactionSource(
		"internal/repository/repository.go", parsed, fset,
		map[string]transactionException{}, map[string]bool{},
	)
	foundNested := false
	for _, item := range violations {
		if strings.Contains(item.reason, "nested transaction") {
			foundNested = true
			break
		}
	}
	if !foundNested {
		t.Fatalf("expected nested transaction violation, got %#v", violations)
	}
}

func TestTransactionCheckerDoesNotPolicePlatformRunnerInternals(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "runner.go", `package postgres
func within(ctx context.Context) error {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil { return err }
	defer tx.Rollback(ctx)
	return tx.Commit(ctx)
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	if violations := checkTransactionSource(
		"internal/platform/postgres/runner.go", parsed, fset,
		map[string]transactionException{}, map[string]bool{},
	); len(violations) != 0 {
		t.Fatalf("Platform Runner internals were incorrectly rejected: %#v", violations)
	}
}

func TestExceptionNameValidationAllowsPointerReceiverSyntaxOnly(t *testing.T) {
	if hasExceptionWildcard("(*scopedPool).begin") {
		t.Fatal("canonical pointer receiver syntax must not be treated as a wildcard")
	}
	if !hasExceptionWildcard("(*scopedPool).begin*") {
		t.Fatal("wildcard after a pointer receiver must be rejected")
	}
	if !hasExceptionWildcard("repository.Method?") {
		t.Fatal("question-mark wildcard must be rejected")
	}
}

func TestExecutorUsageBoundaryRequiresAmbientExecutor(t *testing.T) {
	fset := token.NewFileSet()
	valid, err := parser.ParseFile(fset, "adapter.go", `package postgres
func run(ctx context.Context, runner interface{ Within(context.Context, func(context.Context) error) error }) error {
	return runner.Within(ctx, func(transactionCtx context.Context) error {
		_, ok := platformpostgres.ExecutorFromContext(transactionCtx)
		if !ok { return ErrTransactionRequired }
		return nil
	})
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse valid source: %v", err)
	}
	if violations := checkExecutorUsageBoundary("internal/modules/learning/adapters/postgres/adapter.go", valid, fset); len(violations) != 0 {
		t.Fatalf("valid Executor propagation was rejected: %#v", violations)
	}

	invalid, err := parser.ParseFile(fset, "adapter_bad.go", `package postgres
func run(ctx context.Context, runner interface{ Within(context.Context, func(context.Context) error) error }) error {
	return runner.Within(ctx, func(transactionCtx context.Context) error { return nil })
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse invalid source: %v", err)
	}
	violations := checkExecutorUsageBoundary("internal/modules/learning/adapters/postgres/adapter_bad.go", invalid, fset)
	if len(violations) != 1 || !strings.Contains(violations[0].reason, "ExecutorFromContext") {
		t.Fatalf("expected missing Executor propagation violation, got %#v", violations)
	}
}

func TestTrustedWorkerSystemPoolExceptionIsExactAndNarrow(t *testing.T) {
	fset := token.NewFileSet()
	source := `package postgres
type AnswerAttemptProcessingStore struct { systemPool *pgxpool.Pool }
func NewAnswerAttemptProcessingStore(systemPool *pgxpool.Pool) *AnswerAttemptProcessingStore {
	return &AnswerAttemptProcessingStore{systemPool: systemPool}
}
func (store *AnswerAttemptProcessingStore) MarkAttemptRunning(ctx context.Context) error {
	_, err := store.systemPool.Exec(ctx, "UPDATE answer_attempts SET processing_status = 'running'")
	return err
}
func (store *AnswerAttemptProcessingStore) CompleteEvaluation(ctx context.Context) error {
	_, err := store.systemPool.Exec(ctx, "UPDATE answer_attempts SET processing_status = 'completed'")
	return err
}
func (store *AnswerAttemptProcessingStore) FailAttempt(ctx context.Context) error {
	_, err := store.systemPool.Exec(ctx, "UPDATE answer_attempts SET processing_status = 'failed'")
	return err
}
func (store *AnswerAttemptProcessingStore) checkAttemptState(ctx context.Context) error {
	return store.systemPool.QueryRow(ctx, "SELECT processing_status FROM answer_attempts").Scan()
}
`
	parsed, err := parser.ParseFile(fset, "answer_attempt_processing_store.go", source, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse trusted worker fixture: %v", err)
	}
	const path = "internal/modules/learning/adapters/postgres/answer_attempt_processing_store.go"
	if !isTrustedAnswerAttemptWorkerPoolAdapter(path, parsed) {
		t.Fatal("exact trusted worker adapter should retain its documented System pool")
	}
	if violations := checkPersistencePoolBoundary(path, parsed, fset); len(violations) != 0 {
		t.Fatalf("exact trusted worker adapter was rejected by the pool checker: %#v", violations)
	}
	if violations := checkPersistencePoolBoundary("internal/modules/learning/adapters/postgres/other_store.go", parsed, fset); len(violations) == 0 {
		t.Fatal("a different persistence adapter inherited the worker System pool exception")
	}
	if isTrustedAnswerAttemptWorkerPoolAdapter("internal/modules/learning/adapters/postgres/other_store.go", parsed) {
		t.Fatal("worker System pool exception must not apply to a different file")
	}
	leaking, err := parser.ParseFile(fset, "answer_attempt_processing_store_leaking.go", source+`
func (store *AnswerAttemptProcessingStore) unrelatedOperation() {
	_ = store.systemPool
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse leaking worker fixture: %v", err)
	}
	if isTrustedAnswerAttemptWorkerPoolAdapter(path, leaking) {
		t.Fatal("unlisted worker method must invalidate the narrow System pool exception")
	}
}

func TestTransactionCheckerIgnoresLoginRateLimiterBegin(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "login_limiter.go", `package httpserver
func (h handlers) reserve(ctx context.Context) error {
	_, _, _, err := h.loginLimiter.Begin(ctx, "ip", "email")
	return err
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse rate limiter source: %v", err)
	}
	if violations := checkTransactionSource(
		"internal/httpserver/login_limiter.go", parsed, fset,
		map[string]transactionException{}, map[string]bool{},
	); len(violations) != 0 {
		t.Fatalf("rate-limiter reservation was mistaken for a PostgreSQL transaction: %#v", violations)
	}
}

func TestTransactionCheckerAllowsDocumentedStartupBootstrap(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "admin.go", `package bootstrapadmin
func EnsureInitialAdministrator(ctx context.Context, pool *pgxpool.Pool) error {
	tx, err := pool.Begin(ctx)
	if err != nil { return err }
	defer tx.Rollback(ctx)
	if err := tx.Commit(ctx); err != nil { return err }
	return nil
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse startup bootstrap source: %v", err)
	}
	key := transactionExceptionKey("internal/bootstrapadmin/admin.go", "EnsureInitialAdministrator")
	exceptions := map[string]transactionException{
		key: {
			File:   "internal/bootstrapadmin/admin.go",
			Reason: "one-time startup lifecycle and transaction-scoped lock",
		},
	}
	used := make(map[string]bool)
	if violations := checkTransactionSource(
		"internal/bootstrapadmin/admin.go", parsed, fset, exceptions, used,
	); len(violations) != 0 {
		t.Fatalf("documented startup bootstrap transaction was rejected: %#v", violations)
	}
	if !used[key] {
		t.Fatal("startup bootstrap exception was not marked as used")
	}
}

func TestPlatformAdaptersCanUsePlatformContractsWithoutImportingModules(t *testing.T) {
	const modulePath = "github.com/Quantum103/Telegramm-Bot/backend"
	importer := "internal/platform/eventing/adapters/postgres"

	if !isAdapterPackage(importer, modulePackage{}, false) {
		t.Fatal("Platform adapters must be recognized as adapters")
	}

	platformViolations := checkModularBoundary(
		modulePath,
		importer,
		"internal/platform/postgres",
		modulePath+"/internal/platform/postgres",
		"internal/platform/eventing/adapters/postgres/store.go",
		12,
	)
	if len(platformViolations) != 0 {
		t.Fatalf("Platform adapter unexpectedly violates Platform dependency boundary: %#v", platformViolations)
	}

	moduleViolations := checkModularBoundary(
		modulePath,
		importer,
		"internal/modules/learning/api",
		modulePath+"/internal/modules/learning/api",
		"internal/platform/eventing/adapters/postgres/store.go",
		13,
	)
	if len(moduleViolations) == 0 {
		t.Fatal("Platform adapter must not import a business module")
	}
}
