package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	if violations := checkExecutorUsageBoundary(
		"internal/modules/learning/adapters/postgres/adapter.go", valid, fset,
	); len(violations) != 0 {
		t.Fatalf("ambient Executor propagation was rejected: %#v", violations)
	}

	invalid, err := parser.ParseFile(fset, "adapter_bad.go", `package postgres
func run(ctx context.Context, runner interface{ Within(context.Context, func(context.Context) error) error }) error {
	return runner.Within(ctx, func(transactionCtx context.Context) error { return nil })
}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse invalid source: %v", err)
	}
	violations := checkExecutorUsageBoundary(
		"internal/modules/learning/adapters/postgres/adapter_bad.go", invalid, fset,
	)
	if len(violations) != 1 || !strings.Contains(violations[0].reason, "ExecutorFromContext") {
		t.Fatalf("expected missing Executor propagation violation, got %#v", violations)
	}
}

func TestCompositionSystemPoolRequiresExactException(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "composition.go", `package api
func newServices() { _ = systemPool }
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse composition source: %v", err)
	}
	const file = "cmd/api/composition.go"
	if violations := checkCompositionSystemPoolBoundary(file, parsed, fset, map[string]systemPoolException{}, map[string]bool{}); len(violations) != 1 {
		t.Fatalf("expected undocumented system pool access to fail, got %#v", violations)
	}
	key := systemPoolExceptionKey(file, "newServices")
	used := make(map[string]bool)
	exceptions := map[string]systemPoolException{
		key: {File: file, Functions: []string{"newServices"}, Reason: "Composition Root selects the privileged pool for staff-only adapters."},
	}
	if violations := checkCompositionSystemPoolBoundary(file, parsed, fset, exceptions, used); len(violations) != 0 {
		t.Fatalf("exact system-pool exception was rejected: %#v", violations)
	}
	if !used[key] {
		t.Fatal("system-pool exception was not marked as used")
	}
}

func TestTransactionExceptionReaderRejectsWildcardsAndAcceptsPointerReceiver(t *testing.T) {
	directory := t.TempDir()
	filename := filepath.Join(directory, "exceptions.json")

	valid := `{"exceptions":[{"file":"internal/repository/store.go","functions":["(*Store).save"],"reason":"Standalone atomic store command."}]}`
	if err := os.WriteFile(filename, []byte(valid), 0o600); err != nil {
		t.Fatalf("write valid exception file: %v", err)
	}
	exceptions, err := readTransactionExceptions(filename)
	if err != nil {
		t.Fatalf("read exact pointer-receiver exception: %v", err)
	}
	if _, ok := exceptions[transactionExceptionKey("internal/repository/store.go", "(*Store).save")]; !ok {
		t.Fatal("pointer-receiver exception key was not recorded")
	}

	invalid := `{"exceptions":[{"file":"internal/repository/store.go","functions":["(*Store).save*"],"reason":"too broad"}]}`
	if err := os.WriteFile(filename, []byte(invalid), 0o600); err != nil {
		t.Fatalf("write invalid exception file: %v", err)
	}
	if _, err := readTransactionExceptions(filename); err == nil {
		t.Fatal("wildcard transaction exception was accepted")
	}
}

func TestSystemPoolExceptionReaderRejectsMissingReason(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "system-pool.json")
	invalid := `{"exceptions":[{"file":"cmd/api/wiring.go","functions":["wire"],"reason":" "}]}`
	if err := os.WriteFile(filename, []byte(invalid), 0o600); err != nil {
		t.Fatalf("write system-pool exception file: %v", err)
	}
	if _, err := readSystemPoolExceptions(filename); err == nil {
		t.Fatal("system-pool exception without an architectural reason was accepted")
	}
}

func TestDeclaredFunctionNameUsesExactReceiverSyntax(t *testing.T) {
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, "receivers.go", `package repository
func (r *Store) Save() {}
func (r Store) Read() {}
func SaveAll() {}
`, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse receiver declarations: %v", err)
	}
	got := make([]string, 0, 3)
	for _, declaration := range parsed.Decls {
		if function, ok := declaration.(*ast.FuncDecl); ok {
			got = append(got, declaredFunctionName(function))
		}
	}
	want := []string{"(*Store).Save", "Store.Read", "SaveAll"}
	if len(got) != len(want) {
		t.Fatalf("declared function names = %#v, want %#v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("declared function names = %#v, want %#v", got, want)
		}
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
	if isTrustedAnswerAttemptWorkerPoolAdapter("internal/modules/learning/adapters/postgres/other_store.go", parsed) {
		t.Fatal("worker System pool exception must not apply to a different file")
	}
	if violations := checkPersistencePoolBoundary("internal/modules/learning/adapters/postgres/other_store.go", parsed, fset); len(violations) == 0 {
		t.Fatal("a different adapter must not inherit the trusted worker exception")
	}
}
