// Command architecturecheck validates backend package boundaries without third-party tools.
package main

import (
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type importEdge struct {
	from string
	to   string
	file string
	line int
}

type violation struct {
	file   string
	line   int
	from   string
	to     string
	reason string
}

type exception struct {
	Importer string `json:"importer"`
	Import   string `json:"import"`
	Reason   string `json:"reason"`
}

type exceptionFile struct {
	Exceptions []exception `json:"exceptions"`
}

type modulePackage struct {
	name  string
	layer string
}

func main() {
	root, err := os.Getwd()
	if err != nil {
		fatalf("determine backend root: %v", err)
	}

	modulePath, err := readModulePath(filepath.Join(root, "go.mod"))
	if err != nil {
		fatalf("read Go module: %v", err)
	}

	exceptions, err := readExceptions(filepath.Join(root, "architecture", "legacy_exceptions.json"))
	if err != nil {
		fatalf("read legacy exceptions: %v", err)
	}
	transactionExceptions, err := readTransactionExceptions(filepath.Join(root, "architecture", "transaction_exceptions.json"))
	if err != nil {
		fatalf("read transaction exceptions: %v", err)
	}
	systemPoolExceptions, err := readSystemPoolExceptions(filepath.Join(root, "architecture", "system_pool_exceptions.json"))
	if err != nil {
		fatalf("read system-pool exceptions: %v", err)
	}

	violations, graph, usedExceptions, filesScanned, err := inspect(
		root, modulePath, exceptions, transactionExceptions, systemPoolExceptions,
	)
	if err != nil {
		fatalf("inspect Go packages: %v", err)
	}

	violations = append(violations, detectCycles(graph)...)
	for key, item := range exceptions {
		if !usedExceptions[key] {
			violations = append(violations, violation{
				from:   item.Importer,
				to:     item.Import,
				reason: "stale legacy exception: remove it after the dependency has been eliminated",
			})
		}
	}

	sort.Slice(violations, func(i, j int) bool {
		a, b := violations[i], violations[j]
		if a.file != b.file {
			return a.file < b.file
		}
		if a.line != b.line {
			return a.line < b.line
		}
		if a.from != b.from {
			return a.from < b.from
		}
		return a.to < b.to
	})

	if len(violations) > 0 {
		fmt.Printf("Architecture check failed: %d violation(s) across %d Go file(s).\n", len(violations), filesScanned)
		for _, item := range violations {
			location := item.file
			if item.line > 0 {
				location = fmt.Sprintf("%s:%d", location, item.line)
			} else if location == "" {
				location = "<architecture configuration>"
			}
			if item.from != "" && item.to != "" {
				fmt.Printf(" - %s: %s imports %s: %s\n", location, item.from, item.to, item.reason)
			} else {
				fmt.Printf(" - %s: %s\n", location, item.reason)
			}
		}
		os.Exit(1)
	}

	fmt.Printf("Architecture check passed: %d Go file(s), no forbidden dependencies, transaction-boundary violations or import cycles.\n", filesScanned)
}

func inspect(
	root, modulePath string,
	exceptions map[string]exception,
	transactionExceptions map[string]transactionException,
	systemPoolExceptions map[string]systemPoolException,
) ([]violation, map[string][]importEdge, map[string]bool, int, error) {
	fset := token.NewFileSet()
	graph := make(map[string][]importEdge)
	var violations []violation
	usedExceptions := make(map[string]bool)
	usedTransactionExceptions := make(map[string]bool)
	usedSystemPoolExceptions := make(map[string]bool)
	seenModuleDirs := make(map[string]bool)
	filesScanned := 0
	publicAPISources := make(map[string][]publicAPISourceFile)

	err := filepath.WalkDir(root, func(filename string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			switch entry.Name() {
			case ".git", "vendor", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}

		relFile, err := filepath.Rel(root, filename)
		if err != nil {
			return err
		}
		relFile = filepath.ToSlash(relFile)
		relDir := filepath.ToSlash(filepath.Dir(relFile))
		packagePath := modulePath + "/" + relDir

		parsed, err := parser.ParseFile(fset, filename, nil, parser.AllErrors)
		if err != nil {
			return fmt.Errorf("parse %s: %w", relFile, err)
		}
		filesScanned++

		if moduleInfo, ok := classifyModule(relDir); ok && !validModuleLayer(moduleInfo.layer) && !seenModuleDirs[relDir] {
			position := fset.Position(parsed.Name.Pos())
			violations = append(violations, violation{
				file:   relFile,
				line:   position.Line,
				from:   packagePath,
				reason: "module packages must live under api, domain, application, ports or adapters",
			})
			seenModuleDirs[relDir] = true
		}

		isTest := strings.HasSuffix(filename, "_test.go")
		if !isTest {
			violations = append(violations, checkTransactionSource(
				relFile, parsed, fset, transactionExceptions, usedTransactionExceptions,
			)...)
			violations = append(violations, checkPersistencePoolBoundary(relFile, parsed, fset)...)
			violations = append(violations, checkStudentRLSBoundaries(relFile, parsed, fset)...)
			violations = append(violations, checkExecutorUsageBoundary(relFile, parsed, fset)...)
			violations = append(violations, checkCompositionSystemPoolBoundary(
				relFile, parsed, fset, systemPoolExceptions, usedSystemPoolExceptions,
			)...)
		}
		if !isTest {
			if module, ok := classifyModule(relDir); ok && module.layer == "api" {
				publicAPISources[relDir] = append(publicAPISources[relDir], publicAPISourceFile{path: relFile, parsed: parsed})
			}
		}
		graphNode := packagePath
		if isTest && strings.HasSuffix(parsed.Name.Name, "_test") {
			graphNode += "#external-test"
		}
		if _, ok := graph[graphNode]; !ok {
			graph[graphNode] = nil
		}

		for _, spec := range parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return fmt.Errorf("parse import in %s: %w", relFile, err)
			}
			if !strings.HasPrefix(importPath, modulePath+"/") {
				continue
			}

			position := fset.Position(spec.Pos())
			targetRel := strings.TrimPrefix(importPath, modulePath+"/")
			edge := importEdge{from: graphNode, to: importPath, file: relFile, line: position.Line}
			graph[graphNode] = append(graph[graphNode], edge)

			if isTest {
				continue
			}
			for _, item := range checkLegacyBoundary(relDir, targetRel) {
				key := exceptionKey(item.from, item.to)
				if configured, ok := exceptions[key]; ok {
					usedExceptions[key] = true
					if strings.TrimSpace(configured.Reason) != "" {
						continue
					}
				}
				item.file = relFile
				item.line = position.Line
				violations = append(violations, item)
			}
			violations = append(violations, checkModularBoundary(modulePath, relDir, targetRel, importPath, relFile, position.Line)...)
		}
		return nil
	})
	if err != nil {
		return nil, nil, nil, filesScanned, err
	}

	for packageDir, sources := range publicAPISources {
		violations = append(violations, checkPublicAPIPackage(modulePath, packageDir, sources, fset)...)
	}

	for key, item := range transactionExceptions {
		if !usedTransactionExceptions[key] {
			violations = append(violations, violation{
				file:   item.File,
				from:   key,
				reason: "stale transaction exception: remove it when the direct transaction lifecycle has been migrated",
			})
		}
	}
	for key, item := range systemPoolExceptions {
		if !usedSystemPoolExceptions[key] {
			violations = append(violations, violation{
				file:   item.File,
				from:   key,
				reason: "stale system-pool exception: remove it when the privileged pool is no longer used",
			})
		}
	}

	for node := range graph {
		sort.Slice(graph[node], func(i, j int) bool {
			if graph[node][i].to != graph[node][j].to {
				return graph[node][i].to < graph[node][j].to
			}
			return graph[node][i].file < graph[node][j].file
		})
	}
	return violations, graph, usedExceptions, filesScanned, nil
}

func checkLegacyBoundary(importerRel, targetRel string) []violation {
	var result []violation

	if isWithin(importerRel, "internal/domain") {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "legacy Domain must remain independent of other backend packages; move the dependency behind an application-owned port",
		})
	}

	if isWithin(importerRel, "internal/service") && isWithin(targetRel, "internal/repository") {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "legacy Application services must depend on interfaces, not concrete repository adapters",
		})
	}
	if isWithin(importerRel, "internal/service") && (isWithin(targetRel, "internal/httpserver") || isWithin(targetRel, "internal/telegrambot")) {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "legacy Application services must not depend on inbound transport adapters",
		})
	}
	if isWithin(importerRel, "internal/repository") && (isWithin(targetRel, "internal/service") || isWithin(targetRel, "internal/httpserver") || isWithin(targetRel, "internal/telegrambot")) {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "legacy persistence adapters must not depend on application or inbound transport packages",
		})
	}
	if isWithin(importerRel, "internal/httpserver") && isWithin(targetRel, "internal/telegrambot") {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "HTTP and Telegram inbound adapters must not depend on one another",
		})
	}
	if isWithin(importerRel, "internal/telegrambot") && isWithin(targetRel, "internal/httpserver") {
		result = append(result, violation{
			from:   importerRel,
			to:     targetRel,
			reason: "Telegram and HTTP inbound adapters must not depend on one another",
		})
	}
	return result
}

func checkModularBoundary(modulePath, importerRel, targetRel, targetImport, file string, line int) []violation {
	var result []violation
	sourceModule, sourceIsModule := classifyModule(importerRel)
	targetModule, targetIsModule := classifyModule(targetRel)
	sourceIsCompositionRoot := isWithin(importerRel, "cmd")
	sourceIsPlatform := isWithin(importerRel, "internal/platform")
	targetIsPlatform := isWithin(targetRel, "internal/platform")

	add := func(reason string) {
		result = append(result, violation{
			file:   file,
			line:   line,
			from:   modulePath + "/" + importerRel,
			to:     targetImport,
			reason: reason,
		})
	}

	if strings.HasPrefix(targetRel, "cmd/") && !sourceIsCompositionRoot {
		add("only cmd packages are Composition Roots; application and adapter packages must not import an entry point")
	}

	if sourceIsPlatform {
		if targetIsModule {
			add("Platform is business-agnostic and must not depend on a business module")
		}
		if isWithin(targetRel, "internal/domain") || isWithin(targetRel, "internal/service") || isWithin(targetRel, "internal/repository") || isWithin(targetRel, "internal/httpserver") || isWithin(targetRel, "internal/telegrambot") {
			add("Platform must not depend on legacy business or transport packages")
		}
	}

	if targetIsPlatform && !sourceIsCompositionRoot && !isAdapterPackage(importerRel, sourceModule, sourceIsModule) {
		add("shared Platform infrastructure may be used only by adapters and the Composition Root")
	}

	if sourceIsModule && !targetIsModule && !targetIsPlatform && strings.HasPrefix(targetRel, "internal/") {
		if sourceModule.layer != "adapters" {
			add("new modules must not depend on legacy internal packages; keep infrastructure access in module adapters and Platform")
		}
	}

	if !sourceIsModule && !sourceIsCompositionRoot && !sourceIsPlatform && targetIsModule {
		if !isWithin(importerRel, "internal/httpserver") && !isWithin(importerRel, "internal/telegrambot") {
			add("legacy packages may enter a new module only through its public api package")
		} else if targetModule.layer != "api" {
			add("inbound transport adapters may use only another module's public api package")
		}
	}

	if sourceIsModule && sourceModule.layer == "adapters" &&
		(isWithin(targetRel, "internal/service") || isWithin(targetRel, "internal/repository")) &&
		!isWithin(importerRel, "internal/modules/"+sourceModule.name+"/adapters/legacy") {
		add("module adapters may depend on legacy services or repositories only inside an explicit adapters/legacy compatibility package")
	}

	if sourceIsModule && targetIsModule {
		if sourceModule.name != targetModule.name {
			if sourceModule.layer == "domain" || sourceModule.layer == "ports" || sourceModule.layer == "api" {
				add("Domain, Ports and public API packages must not depend on another business module")
			} else if targetModule.layer != "api" {
				add("cross-module dependencies must target only the other module's public api package")
			}
		} else {
			switch sourceModule.layer {
			case "domain":
				if targetModule.layer != "domain" {
					add("Domain may depend only on its own Domain packages")
				}
			case "ports":
				if targetModule.layer != "domain" {
					add("Ports may depend only on their own module's Domain")
				}
			case "application":
				if targetModule.layer != "domain" && targetModule.layer != "ports" {
					add("Application may depend only on its own Domain and Ports")
				}
			case "adapters":
				if targetModule.layer != "domain" && targetModule.layer != "ports" && targetModule.layer != "application" {
					add("Adapters may depend inward on their own Domain, Ports and Application")
				}
			case "api":
				if targetModule.layer != "domain" && targetModule.layer != "application" {
					add("public api may expose Application and Domain contracts, not Ports or Adapters")
				}
			}
		}
	}

	return result
}

func validModuleLayer(layer string) bool {
	switch layer {
	case "api", "domain", "application", "ports", "adapters":
		return true
	default:
		return false
	}
}

func isAdapterPackage(importerRel string, source modulePackage, sourceIsModule bool) bool {
	if sourceIsModule {
		return source.layer == "adapters"
	}
	if isWithin(importerRel, "internal/platform") {
		platformRelative := strings.TrimPrefix(importerRel, "internal/platform/")
		parts := strings.Split(platformRelative, "/")
		return len(parts) >= 3 && parts[1] == "adapters"
	}
	return isWithin(importerRel, "internal/config") ||
		isWithin(importerRel, "internal/database") ||
		isWithin(importerRel, "internal/repository") ||
		isWithin(importerRel, "internal/httpserver") ||
		isWithin(importerRel, "internal/telegrambot")
}

func classifyModule(rel string) (modulePackage, bool) {
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) < 3 || parts[0] != "internal" || parts[1] != "modules" {
		return modulePackage{}, false
	}
	layer := "private"
	if len(parts) >= 4 {
		layer = parts[3]
	}
	return modulePackage{name: parts[2], layer: layer}, true
}

func isWithin(value, prefix string) bool {
	return value == prefix || strings.HasPrefix(value, prefix+"/")
}

func detectCycles(graph map[string][]importEdge) []violation {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make(map[string]int, len(graph))
	stack := make([]string, 0, len(graph))
	stackIndex := make(map[string]int, len(graph))
	var result []violation

	var visit func(string)
	visit = func(node string) {
		state[node] = visiting
		stackIndex[node] = len(stack)
		stack = append(stack, node)
		for _, edge := range graph[node] {
			if state[edge.to] == unvisited {
				visit(edge.to)
				continue
			}
			if state[edge.to] == visiting {
				start := stackIndex[edge.to]
				cycle := append(append([]string{}, stack[start:]...), edge.to)
				result = append(result, violation{
					file:   edge.file,
					line:   edge.line,
					from:   edge.from,
					to:     edge.to,
					reason: "cyclic Go package dependency detected: " + strings.Join(cycle, " -> "),
				})
			}
		}
		stack = stack[:len(stack)-1]
		delete(stackIndex, node)
		state[node] = visited
	}

	nodes := make([]string, 0, len(graph))
	for node := range graph {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	for _, node := range nodes {
		if state[node] == unvisited {
			visit(node)
		}
	}
	return result
}

func readModulePath(filename string) (string, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(content), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) == 2 && fields[0] == "module" {
			return fields[1], nil
		}
	}
	return "", fmt.Errorf("module directive not found in %s", filename)
}

func readExceptions(filename string) (map[string]exception, error) {
	content, err := os.ReadFile(filename)
	if err != nil {
		return nil, err
	}
	var config exceptionFile
	if err := json.Unmarshal(content, &config); err != nil {
		return nil, err
	}
	result := make(map[string]exception, len(config.Exceptions))
	for _, item := range config.Exceptions {
		if strings.TrimSpace(item.Importer) == "" || strings.TrimSpace(item.Import) == "" || strings.TrimSpace(item.Reason) == "" {
			return nil, fmt.Errorf("every exception requires exact importer, import and non-empty reason")
		}
		if strings.ContainsAny(item.Importer+item.Import, "*?") {
			return nil, fmt.Errorf("wildcards are not allowed in legacy exceptions: %q -> %q", item.Importer, item.Import)
		}
		key := exceptionKey(item.Importer, item.Import)
		if _, exists := result[key]; exists {
			return nil, fmt.Errorf("duplicate legacy exception: %s -> %s", item.Importer, item.Import)
		}
		result[key] = item
	}
	return result, nil
}

func exceptionKey(importer, imported string) string {
	return importer + " -> " + imported
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "architecture check: "+format+"\n", args...)
	os.Exit(2)
}
