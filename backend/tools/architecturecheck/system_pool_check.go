package main

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/token"
	"os"
	"path/filepath"
	"strings"
)

type systemPoolException struct {
	File      string   `json:"file"`
	Functions []string `json:"functions"`
	Reason    string   `json:"reason"`
}

type systemPoolExceptionFile struct {
	Exceptions []systemPoolException `json:"exceptions"`
}

func readSystemPoolExceptions(filename string) (map[string]systemPoolException, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	var config systemPoolExceptionFile
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, fmt.Errorf("decode system-pool exceptions: %w", err)
	}

	result := make(map[string]systemPoolException)
	for _, item := range config.Exceptions {
		item.File = filepath.ToSlash(filepath.Clean(item.File))
		if item.File == "." || item.File == "" || strings.HasPrefix(item.File, "../") ||
			filepath.IsAbs(item.File) || !isWithin(item.File, "cmd") ||
			strings.TrimSpace(item.Reason) == "" || len(item.Functions) == 0 {
			return nil, fmt.Errorf("every system-pool exception requires a cmd-relative file, exact functions and a non-empty reason")
		}
		if strings.ContainsAny(item.File, "*?") {
			return nil, fmt.Errorf("wildcards are not allowed in system-pool exception file %q", item.File)
		}
		for _, function := range item.Functions {
			function = strings.TrimSpace(function)
			if function == "" || strings.ContainsAny(function, "*?") {
				return nil, fmt.Errorf("system-pool exceptions require exact function names: %q", function)
			}
			key := transactionExceptionKey(item.File, function)
			if _, exists := result[key]; exists {
				return nil, fmt.Errorf("duplicate system-pool exception: %s", key)
			}
			result[key] = systemPoolException{File: item.File, Functions: []string{function}, Reason: strings.TrimSpace(item.Reason)}
		}
	}
	return result, nil
}

func checkCompositionSystemPoolBoundary(
	file string,
	parsed *ast.File,
	fset *token.FileSet,
	exceptions map[string]systemPoolException,
	usedExceptions map[string]bool,
) []violation {
	if parsed == nil || !isWithin(file, "cmd") {
		return nil
	}

	var violations []violation
	for _, declaration := range parsed.Decls {
		function, ok := declaration.(*ast.FuncDecl)
		if !ok || function.Body == nil {
			continue
		}

		functionName := transactionFunctionName(function)
		systemPoolLine := 0
		ast.Inspect(function.Body, func(node ast.Node) bool {
			switch item := node.(type) {
			case *ast.Ident:
				switch item.Name {
				case "systemPool", "systemDB", "systemDatabase", "bypassRLSPool", "privilegedPool":
					if systemPoolLine == 0 {
						systemPoolLine = fset.Position(item.Pos()).Line
					}
				}
			case *ast.SelectorExpr:
				if pool, ok := item.X.(*ast.Ident); ok && pool.Name == "pools" && item.Sel.Name == "System" {
					if systemPoolLine == 0 {
						systemPoolLine = fset.Position(item.Pos()).Line
					}
				}
			}
			return true
		})
		if systemPoolLine == 0 {
			continue
		}

		key := transactionExceptionKey(file, functionName)
		if configured, allowed := exceptions[key]; allowed && strings.TrimSpace(configured.Reason) != "" {
			usedExceptions[key] = true
			continue
		}
		violations = append(violations, violation{
			file:   file,
			line:   systemPoolLine,
			from:   functionName,
			to:     "database.Pools.System",
			reason: "system/BYPASSRLS pool use in the Composition Root must be explicitly allowlisted with a function-level architectural reason; student-facing persistence must use Runtime and Student RLS",
		})
	}
	return violations
}
