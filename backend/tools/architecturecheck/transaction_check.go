package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type transactionException struct {
	File      string   `json:"file"`
	Functions []string `json:"functions"`
	Reason    string   `json:"reason"`
}

type transactionExceptionFile struct {
	Exceptions []transactionException `json:"exceptions"`
}

type transactionCall struct {
	method string
	line   int
}

func readTransactionExceptions(filename string) (map[string]transactionException, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}

	var config transactionExceptionFile
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, fmt.Errorf("decode transaction exceptions: %w", err)
	}

	result := make(map[string]transactionException)
	for _, item := range config.Exceptions {
		item.File = filepath.ToSlash(filepath.Clean(item.File))
		if item.File == "." || item.File == "" || strings.HasPrefix(item.File, "../") ||
			filepath.IsAbs(item.File) || strings.TrimSpace(item.Reason) == "" || len(item.Functions) == 0 {
			return nil, fmt.Errorf("every transaction exception requires a repository-relative file, exact functions and a non-empty reason")
		}
		if strings.ContainsAny(item.File, "*?") {
			return nil, fmt.Errorf("wildcards are not allowed in transaction exception file %q", item.File)
		}
		for _, function := range item.Functions {
			function = strings.TrimSpace(function)
			if function == "" || hasExceptionWildcard(function) {
				return nil, fmt.Errorf("transaction exceptions require exact function names: %q", function)
			}
			key := transactionExceptionKey(item.File, function)
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("duplicate transaction exception: %s", key)
			}
			result[key] = transactionException{File: item.File, Functions: []string{function}, Reason: strings.TrimSpace(item.Reason)}
		}
	}
	return result, nil
}

func hasExceptionWildcard(value string) bool {
	if strings.Contains(value, "?") {
		return true
	}
	if !strings.Contains(value, "*") {
		return false
	}
	// The single asterisk in Go's canonical "(*T).Method" receiver spelling
	// is syntax, not a wildcard. Any other asterisk is forbidden.
	return strings.Count(value, "*") != 1 ||
		!strings.HasPrefix(value, "(*") ||
		!strings.Contains(value, ").")
}

func transactionExceptionKey(file, function string) string {
	return filepath.ToSlash(file) + "::" + function
}

func transactionFunctionName(declaration *ast.FuncDecl) string {
	if declaration == nil || declaration.Name == nil {
		return ""
	}
	if declaration.Recv == nil || len(declaration.Recv.List) == 0 {
		return declaration.Name.Name
	}

	switch receiver := declaration.Recv.List[0].Type.(type) {
	case *ast.Ident:
		return receiver.Name + "." + declaration.Name.Name
	case *ast.StarExpr:
		if name, ok := receiver.X.(*ast.Ident); ok {
			return "(*" + name.Name + ")." + declaration.Name.Name
		}
	}
	return declaration.Name.Name
}

func checkTransactionSource(
	file string,
	parsed *ast.File,
	fset *token.FileSet,
	exceptions map[string]transactionException,
	usedExceptions map[string]bool,
) []violation {
	if parsed == nil || isWithin(file, "internal/platform/postgres") {
		return nil
	}

	var violations []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}

		functionName := transactionFunctionName(function)
		var calls []transactionCall
		hasBegin := false
		hasAmbientTransactionAccess := false

		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			method := ""
			switch function := call.Fun.(type) {
			case *ast.SelectorExpr:
				method = function.Sel.Name
			case *ast.Ident:
				method = function.Name
			}
			if method == "" {
				return true
			}

			switch method {
			case "Begin", "BeginTx":
				if isRateLimiterBegin(call) {
					return true
				}
				hasBegin = true
				calls = append(calls, transactionCall{method: method, line: fset.Position(call.Pos()).Line})
			case "Commit", "Rollback":
				calls = append(calls, transactionCall{method: method, line: fset.Position(call.Pos()).Line})
			case "ExecutorFromContext", "HasTransaction",
				"withinPlatformTransaction", "withinSystemPlatformTransaction", "withinStudentTransaction":
				hasAmbientTransactionAccess = true
			}
			return true
		})

		if len(calls) == 0 {
			continue
		}

		if hasBegin && hasAmbientTransactionAccess {
			violations = append(violations, violation{
				file:   file,
				line:   fset.Position(function.Pos()).Line,
				from:   functionName,
				reason: "possible nested transaction: this function opens a transaction while also accessing an ambient Platform transaction; reuse ExecutorFromContext instead",
			})
		}

		key := transactionExceptionKey(file, functionName)
		if configured, allowed := exceptions[key]; allowed && strings.TrimSpace(configured.Reason) != "" {
			usedExceptions[key] = true
			continue
		}

		for _, call := range calls {
			reason := "direct PostgreSQL " + call.method + " bypasses Platform TransactionRunner; use TransactionRunner.Within and its ambient Executor"
			if call.method == "Commit" || call.method == "Rollback" {
				reason = "manual transaction " + call.method + " must be owned by Platform TransactionRunner, not a business repository"
			}
			violations = append(violations, violation{
				file:   file,
				line:   call.line,
				from:   functionName,
				reason: reason,
			})
		}
	}
	return violations
}

func isRateLimiterBegin(call *ast.CallExpr) bool {
	selector, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || selector.Sel.Name != "Begin" {
		return false
	}
	var receiverName string
	switch receiver := selector.X.(type) {
	case *ast.Ident:
		receiverName = receiver.Name
	case *ast.SelectorExpr:
		receiverName = receiver.Sel.Name
	}
	return strings.Contains(strings.ToLower(receiverName), "limiter")
}

func checkPersistencePoolBoundary(file string, parsed *ast.File, fset *token.FileSet) []violation {
	if parsed == nil {
		return nil
	}
	module, isModule := classifyModule(filepath.ToSlash(filepath.Dir(file)))
	if !isModule || module.layer != "adapters" {
		return nil
	}
	// This exact adapter is a trusted background worker. It is not exposed
	// through learner-facing APIs and must update answer attempts across
	// students. Only its enumerated systemPool functions are permitted.
	if isTrustedAnswerAttemptWorkerPoolAdapter(file, parsed) {
		return nil
	}

	var violations []violation
	ast.Inspect(parsed, func(node ast.Node) bool {
		switch item := node.(type) {
		case *ast.Ident:
			switch item.Name {
			case "systemPool", "systemDB", "bypassRLSPool", "privilegedPool":
				position := fset.Position(item.Pos())
				violations = append(violations, violation{
					file:   file,
					line:   position.Line,
					from:   module.name,
					to:     item.Name,
					reason: "business-module persistence adapters must use the runtime pool; the BYPASSRLS/system pool is restricted to the Composition Root and the audited legacy scoped-pool boundary",
				})
			}
		case *ast.BasicLit:
			if item.Kind != token.STRING {
				return true
			}
			value, err := strconv.Unquote(item.Value)
			if err == nil && (strings.Contains(value, "bible_system") || strings.Contains(value, "BYPASSRLS")) {
				position := fset.Position(item.Pos())
				violations = append(violations, violation{
					file:   file,
					line:   position.Line,
					from:   module.name,
					to:     value,
					reason: "business-module persistence adapters must not select or connect to the privileged system database role",
				})
			}
		}
		return true
	})
	return violations
}

func isTrustedAnswerAttemptWorkerPoolAdapter(file string, parsed *ast.File) bool {
	if filepath.ToSlash(file) != "internal/modules/learning/adapters/postgres/answer_attempt_processing_store.go" {
		return false
	}
	expected := map[string]bool{
		"NewAnswerAttemptProcessingStore":                    false,
		"(*AnswerAttemptProcessingStore).MarkAttemptRunning": false,
		"(*AnswerAttemptProcessingStore).CompleteEvaluation": false,
		"(*AnswerAttemptProcessingStore).FailAttempt":        false,
		"(*AnswerAttemptProcessingStore).checkAttemptState":  false,
	}
	fieldFound := false
	for _, declaration := range parsed.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			name := transactionFunctionName(value)
			usesSystemPool := false
			ast.Inspect(value, func(node ast.Node) bool {
				identifier, ok := node.(*ast.Ident)
				if ok && identifier.Name == "systemPool" {
					usesSystemPool = true
				}
				return true
			})
			if usesSystemPool {
				if _, allowed := expected[name]; !allowed {
					return false
				}
				expected[name] = true
			}
		case *ast.GenDecl:
			for _, spec := range value.Specs {
				typeSpec, ok := spec.(*ast.TypeSpec)
				if !ok || typeSpec.Name.Name != "AnswerAttemptProcessingStore" {
					continue
				}
				structure, ok := typeSpec.Type.(*ast.StructType)
				if !ok {
					return false
				}
				for _, field := range structure.Fields.List {
					for _, name := range field.Names {
						if name.Name == "systemPool" {
							fieldFound = true
						}
					}
				}
			}
		}
	}
	if !fieldFound {
		return false
	}
	for _, found := range expected {
		if !found {
			return false
		}
	}
	return true
}

func checkStudentRLSBoundaries(file string, parsed *ast.File, fset *token.FileSet) []violation {
	if parsed == nil {
		return nil
	}

	requiredIdentifiers := map[string][]string{
		"internal/modules/learning/adapters/postgres/student_transaction.go": {
			"ExecutorFromContext", "StudentTransactionFromContext",
			"WithStudentTransaction", "setStudentRLS",
		},
		"internal/modules/identityaccess/adapters/postgres/student_access.go": {
			"StudentTransactionFromContext", "runtimePool",
		},
		"internal/modules/identityaccess/adapters/postgres/student_identity.go": {
			"runtimePool",
		},
		"internal/repository/scoped_pool.go": {
			"studentPool", "systemPool", "withSystemAccess",
		},
	}
	requiredStrings := map[string][]string{
		"internal/modules/identityaccess/adapters/postgres/student_access.go": {
			"app.rls_student_id",
		},
		"internal/modules/identityaccess/adapters/postgres/student_identity.go": {
			"app.rls_student_id", "app.rls_telegram_id",
		},
		"internal/repository/scoped_pool.go": {
			"set_config", "app.rls_student_id", "app.rls_telegram_id",
		},
	}

	identifiers := make(map[string]bool)
	var stringLiterals strings.Builder
	ast.Inspect(parsed, func(node ast.Node) bool {
		switch item := node.(type) {
		case *ast.Ident:
			identifiers[item.Name] = true
		case *ast.BasicLit:
			if item.Kind == token.STRING {
				if value, err := strconv.Unquote(item.Value); err == nil {
					stringLiterals.WriteString(value)
					stringLiterals.WriteByte('\n')
				}
			}
		}
		return true
	})

	var violations []violation
	for _, name := range requiredIdentifiers[file] {
		if identifiers[name] {
			continue
		}
		violations = append(violations, violation{
			file:   file,
			line:   1,
			from:   file,
			to:     name,
			reason: "Student RLS boundary regression: required ambient transaction/runtime-pool capability is missing",
		})
	}
	for _, value := range requiredStrings[file] {
		if strings.Contains(stringLiterals.String(), value) {
			continue
		}
		violations = append(violations, violation{
			file:   file,
			line:   1,
			from:   file,
			to:     value,
			reason: "Student RLS boundary regression: required transaction-local RLS context is missing",
		})
	}
	return violations
}

func checkExecutorUsageBoundary(file string, parsed *ast.File, fset *token.FileSet) []violation {
	if parsed == nil || !isWithin(file, "internal/modules") || !strings.Contains(file, "/adapters/") {
		return nil
	}
	var violations []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		usesRunnerWithin, usesExecutor, usesAuditedWrapper := false, false, false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch callable := call.Fun.(type) {
			case *ast.SelectorExpr:
				if callable.Sel.Name == "Within" {
					usesRunnerWithin = true
				}
				if callable.Sel.Name == "ExecutorFromContext" {
					usesExecutor = true
				}
			case *ast.Ident:
				switch callable.Name {
				case "withinStudentTransaction", "withinPlatformTransaction", "withinSystemPlatformTransaction":
					usesAuditedWrapper = true
				}
			}
			return true
		})
		if usesRunnerWithin && !usesExecutor && !usesAuditedWrapper {
			violations = append(violations, violation{
				file:   file,
				line:   fset.Position(function.Pos()).Line,
				from:   transactionFunctionName(function),
				reason: "TransactionRunner.Within must propagate and consume ExecutorFromContext or use an audited transaction wrapper",
			})
		}
	}
	return violations
}
