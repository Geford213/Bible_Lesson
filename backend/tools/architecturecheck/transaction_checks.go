package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"sort"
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

type systemPoolException struct {
	File      string   `json:"file"`
	Functions []string `json:"functions"`
	Reason    string   `json:"reason"`
}

type systemPoolExceptionFile struct {
	Exceptions []systemPoolException `json:"exceptions"`
}

type transactionCall struct {
	name string
	pos  token.Pos
}

func transactionExceptionKey(file, function string) string {
	return filepath.ToSlash(file) + "::" + function
}

func systemPoolExceptionKey(file, function string) string {
	return filepath.ToSlash(file) + "::" + function
}

// Pointer receiver syntax contains a literal '*' but is canonical syntax, not
// a wildcard. All other '*' and '?' characters are rejected in exception names.
func hasExceptionWildcard(value string) bool {
	canonical := strings.ReplaceAll(value, "(*", "(")
	return strings.ContainsAny(canonical, "*?")
}

func readTransactionExceptions(filename string) (map[string]transactionException, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	var config transactionExceptionFile
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, err
	}
	result := make(map[string]transactionException)
	for _, item := range config.Exceptions {
		if strings.TrimSpace(item.File) == "" || strings.TrimSpace(item.Reason) == "" || len(item.Functions) == 0 {
			return nil, fmt.Errorf("every transaction exception requires file, functions and non-empty reason")
		}
		if filepath.IsAbs(item.File) || filepath.ToSlash(filepath.Clean(item.File)) != filepath.ToSlash(item.File) ||
			strings.HasPrefix(item.File, "../") {
			return nil, fmt.Errorf("transaction exception file must be a clean repository-relative path: %q", item.File)
		}
		seen := make(map[string]bool)
		for _, function := range item.Functions {
			function = strings.TrimSpace(function)
			if function == "" || hasExceptionWildcard(function) {
				return nil, fmt.Errorf("transaction exception function must be exact (wildcards are not allowed): %q", function)
			}
			if seen[function] {
				return nil, fmt.Errorf("duplicate transaction exception function: %s %s", item.File, function)
			}
			seen[function] = true
			key := transactionExceptionKey(item.File, function)
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("duplicate transaction exception: %s", key)
			}
			result[key] = transactionException{File: filepath.ToSlash(item.File), Functions: []string{function}, Reason: strings.TrimSpace(item.Reason)}
		}
	}
	return result, nil
}

func readSystemPoolExceptions(filename string) (map[string]systemPoolException, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	var config systemPoolExceptionFile
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, err
	}
	result := make(map[string]systemPoolException)
	for _, item := range config.Exceptions {
		if strings.TrimSpace(item.File) == "" || strings.TrimSpace(item.Reason) == "" || len(item.Functions) == 0 {
			return nil, fmt.Errorf("every system-pool exception requires file, functions and non-empty reason")
		}
		if filepath.IsAbs(item.File) || filepath.ToSlash(filepath.Clean(item.File)) != filepath.ToSlash(item.File) ||
			strings.HasPrefix(item.File, "../") {
			return nil, fmt.Errorf("system-pool exception file must be a clean repository-relative path: %q", item.File)
		}
		seen := make(map[string]bool)
		for _, function := range item.Functions {
			function = strings.TrimSpace(function)
			if function == "" || hasExceptionWildcard(function) {
				return nil, fmt.Errorf("system-pool exception function must be exact (wildcards are not allowed): %q", function)
			}
			if seen[function] {
				return nil, fmt.Errorf("duplicate system-pool exception function: %s %s", item.File, function)
			}
			seen[function] = true
			key := systemPoolExceptionKey(item.File, function)
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("duplicate system-pool exception: %s", key)
			}
			result[key] = systemPoolException{File: filepath.ToSlash(item.File), Functions: []string{function}, Reason: strings.TrimSpace(item.Reason)}
		}
	}
	return result, nil
}

func checkTransactionSource(
	file string,
	parsed *ast.File,
	fset *token.FileSet,
	exceptions map[string]transactionException,
	usedExceptions map[string]bool,
) []violation {
	if isWithin(file, "internal/platform/postgres") || isWithin(file, "internal/platform") {
		return nil
	}
	if !isWithin(file, "internal/repository") &&
		!(isWithin(file, "internal/modules") && strings.Contains(file, "/adapters/")) {
		return nil
	}

	var result []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		name := declaredFunctionName(function)
		key := transactionExceptionKey(file, name)

		var calls []transactionCall
		transactionVars := make(map[string]bool)
		hasAmbientExecutor := false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch current := node.(type) {
			case *ast.AssignStmt:
				for _, rhs := range current.Rhs {
					call, ok := rhs.(*ast.CallExpr)
					if !ok {
						continue
					}
					selector, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || (selector.Sel.Name != "Begin" && selector.Sel.Name != "BeginTx") {
						continue
					}
					for _, lhs := range current.Lhs {
						if identifier, ok := lhs.(*ast.Ident); ok && identifier.Name != "_" {
							transactionVars[identifier.Name] = true
						}
					}
				}
			case *ast.CallExpr:
				selector, ok := current.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				switch selector.Sel.Name {
				case "Begin", "BeginTx", "Commit", "Rollback":
					calls = append(calls, transactionCall{name: selector.Sel.Name, pos: current.Pos()})
				case "ExecutorFromContext", "StudentTransactionFromContext", "HasTransaction":
					hasAmbientExecutor = true
				}
			}
			return true
		})
		if len(calls) == 0 {
			continue
		}

		if _, allowed := exceptions[key]; allowed {
			usedExceptions[key] = true
			continue
		}

		hasBegin := false
		for _, call := range calls {
			if call.name == "Begin" || call.name == "BeginTx" {
				hasBegin = true
				position := fset.Position(call.pos)
				result = append(result, violation{
					file: file, line: position.Line,
					from:   key,
					reason: "direct Begin/BeginTx is outside Platform TransactionRunner; use Within and the context Executor",
				})
			}
		}
		for _, call := range calls {
			if call.name != "Commit" && call.name != "Rollback" {
				continue
			}
			position := fset.Position(call.pos)
			result = append(result, violation{
				file: file, line: position.Line,
				from:   key,
				reason: "manual Commit/Rollback is outside Platform TransactionRunner; transaction lifecycle must be runner-owned",
			})
		}
		if hasBegin && hasAmbientExecutor {
			position := fset.Position(calls[0].pos)
			result = append(result, violation{
				file: file, line: position.Line,
				from:   key,
				reason: "potential nested transaction: this function opens a transaction while also consuming an ambient transaction Executor",
			})
		}
	}
	return result
}

func declaredFunctionName(function *ast.FuncDecl) string {
	if function.Recv == nil || len(function.Recv.List) == 0 {
		return function.Name.Name
	}
	receiver := receiverTypeName(function.Recv.List[0].Type)
	if receiver == "" {
		return function.Name.Name
	}
	if strings.HasPrefix(receiver, "*") {
		return "(" + receiver + ")." + function.Name.Name
	}
	return receiver + "." + function.Name.Name
}

func receiverTypeName(expression ast.Expr) string {
	switch value := expression.(type) {
	case *ast.Ident:
		return value.Name
	case *ast.StarExpr:
		return "*" + receiverTypeName(value.X)
	case *ast.SelectorExpr:
		return receiverTypeName(value.X) + "." + value.Sel.Name
	case *ast.IndexExpr:
		return receiverTypeName(value.X) + "[" + receiverTypeName(value.Index) + "]"
	case *ast.IndexListExpr:
		parts := make([]string, 0, len(value.Indices))
		for _, index := range value.Indices {
			parts = append(parts, receiverTypeName(index))
		}
		return receiverTypeName(value.X) + "[" + strings.Join(parts, ",") + "]"
	default:
		return ""
	}
}

func checkPersistencePoolBoundary(file string, parsed *ast.File, fset *token.FileSet) []violation {
	module, ok := classifyModule(filepath.ToSlash(filepath.Dir(file)))
	if !ok || module.layer != "adapters" {
		return nil
	}
	// This exact adapter is a trusted background worker: it is not exposed
	// through learner-facing APIs and must update answer attempts across
	// students. Its five systemPool methods are intentionally isolated here.
	if isTrustedAnswerAttemptWorkerPoolAdapter(file, parsed) {
		return nil
	}
	var result []violation
	ast.Inspect(parsed, func(node ast.Node) bool {
		identifier, ok := node.(*ast.Ident)
		if !ok || !isSystemPoolIdentifier(identifier.Name) {
			return true
		}
		position := fset.Position(identifier.Pos())
		result = append(result, violation{
			file: file, line: position.Line,
			from:   module.name,
			to:     identifier.Name,
			reason: "business persistence adapters must use the runtime pool; privileged system-pool selection belongs in reviewed Composition Root wiring",
		})
		return true
	})
	return result
}

func isTrustedAnswerAttemptWorkerPoolAdapter(file string, parsed *ast.File) bool {
	if filepath.ToSlash(file) != "internal/modules/learning/adapters/postgres/answer_attempt_processing_store.go" {
		return false
	}
	expected := map[string]bool{
		"NewAnswerAttemptProcessingStore":                       false,
		"(*AnswerAttemptProcessingStore).MarkAttemptRunning":   false,
		"(*AnswerAttemptProcessingStore).CompleteEvaluation":   false,
		"(*AnswerAttemptProcessingStore).FailAttempt":          false,
		"(*AnswerAttemptProcessingStore).checkAttemptState":    false,
	}
	fieldFound := false
	for _, declaration := range parsed.Decls {
		switch value := declaration.(type) {
		case *ast.FuncDecl:
			name := declaredFunctionName(value)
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

func isSystemPoolIdentifier(name string) bool {
	switch name {
	case "systemPool", "systemDB", "systemExecutor", "systemTx", "SystemPool":
		return true
	default:
		return false
	}
}

func checkCompositionSystemPoolBoundary(
	file string,
	parsed *ast.File,
	fset *token.FileSet,
	exceptions map[string]systemPoolException,
	used map[string]bool,
) []violation {
	if !isWithin(file, "cmd/api") {
		return nil
	}
	var result []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		usesSystemPool := false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			identifier, ok := node.(*ast.Ident)
			if ok && isSystemPoolIdentifier(identifier.Name) {
				usesSystemPool = true
			}
			return true
		})
		if !usesSystemPool {
			continue
		}
		key := systemPoolExceptionKey(file, declaredFunctionName(function))
		if _, allowed := exceptions[key]; allowed {
			used[key] = true
			continue
		}
		position := fset.Position(function.Pos())
		result = append(result, violation{
			file: file, line: position.Line,
			from:   key,
			reason: "System pool may be selected only by an exact, documented Composition Root exception",
		})
	}
	return result
}

func checkStudentRLSBoundaries(file string, parsed *ast.File, fset *token.FileSet) []violation {
	needs := map[string][]string{
		"internal/modules/learning/adapters/postgres/student_transaction.go": {
			"ExecutorFromContext", "StudentTransactionFromContext", "WithStudentTransaction", "setStudentRLS",
		},
		"internal/modules/identityaccess/adapters/postgres/student_identity.go": {
			"runtimePool", "beginScoped", "set_config", "app.rls_student_id", "app.rls_telegram_id",
		},
		"internal/modules/identityaccess/adapters/postgres/student_access.go": {
			"runtimePool", "StudentTransactionFromContext", "set_config", "app.rls_student_id",
		},
	}
	required, ok := needs[filepath.ToSlash(file)]
	if !ok {
		return nil
	}
	present := make(map[string]bool)
	var stringLiterals []string
	ast.Inspect(parsed, func(node ast.Node) bool {
		switch value := node.(type) {
		case *ast.Ident:
			present[value.Name] = true
		case *ast.SelectorExpr:
			present[value.Sel.Name] = true
		case *ast.BasicLit:
			if value.Kind.String() == "STRING" {
				unquoted := strings.Trim(value.Value, "\"`")
				present[unquoted] = true
				stringLiterals = append(stringLiterals, unquoted)
			}
		}
		return true
	})
	var result []violation
	for _, name := range required {
		if present[name] {
			continue
		}
		foundInString := false
		for _, literal := range stringLiterals {
			if strings.Contains(literal, name) {
				foundInString = true
				break
			}
		}
		if foundInString {
			continue
		}
		result = append(result, violation{
			file:   file,
			from:   file,
			reason: "Student RLS propagation boundary is incomplete: required scope/executor marker " + name + " is missing",
		})
	}
	_ = fset
	return result
}

func checkExecutorUsageBoundary(file string, parsed *ast.File, fset *token.FileSet) []violation {
	if !isWithin(file, "internal/modules") || !strings.Contains(file, "/adapters/") ||
		isWithin(file, "internal/platform") {
		return nil
	}
	var result []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}
		usesWithin, usesExecutor, usesTransactionWrapper := false, false, false
		ast.Inspect(function.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			switch callable := call.Fun.(type) {
			case *ast.SelectorExpr:
				if callable.Sel.Name == "Within" {
					usesWithin = true
				}
				if callable.Sel.Name == "ExecutorFromContext" {
					usesExecutor = true
				}
			case *ast.Ident:
				switch callable.Name {
				case "withinStudentTransaction", "withinPlatformTransaction", "withinSystemPlatformTransaction":
					usesTransactionWrapper = true
				}
			}
			return true
		})
		if usesWithin && !usesExecutor && !usesTransactionWrapper {
			position := fset.Position(function.Pos())
			result = append(result, violation{
				file: file, line: position.Line,
				from:   declaredFunctionName(function),
				reason: "TransactionRunner.Within must propagate and consume ExecutorFromContext or use an audited transaction wrapper",
			})
		}
	}
	return result
}

func sortedTransactionExceptionKeys(values map[string]transactionException) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
