package main

import (
	"go/ast"
	"go/token"
	"strconv"
	"strings"
)

type publicAPISourceFile struct {
	path   string
	parsed *ast.File
}

type publicAPITypeDefinition struct {
	expression    ast.Expr
	typeParams    *ast.FieldList
	domainImports map[string]string
}

type publicAPIDomainReference struct {
	importPath string
	typeName   string
	position   token.Pos
}

func checkPublicAPIPackage(
	modulePath string,
	importerRel string,
	sources []publicAPISourceFile,
	fset *token.FileSet,
) []violation {
	module, ok := classifyModule(importerRel)
	if !ok || module.layer != "api" {
		return nil
	}

	definitions := make(map[string]publicAPITypeDefinition)
	importsByFile := make(map[*ast.File]map[string]string)
	var violations []violation

	// A public Module API is a business contract, not a persistence boundary.
	// Keep database drivers and local persistence adapters private to adapters.
	for _, source := range sources {
		for _, spec := range source.parsed.Imports {
			importPath, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				continue
			}
			isDatabaseDriver := importPath == "database/sql" ||
				strings.HasPrefix(importPath, "github.com/jackc/pgx")
			isLocalAdapter := strings.HasPrefix(
				importPath,
				modulePath+"/internal/modules/"+module.name+"/adapters/",
			)
			if !isDatabaseDriver && !isLocalAdapter {
				continue
			}
			violations = append(violations, violation{
				file:   source.path,
				line:   fset.Position(spec.Pos()).Line,
				from:   modulePath + "/" + importerRel,
				to:     importPath,
				reason: "public api packages must not import database drivers or persistence adapters; expose API-owned contracts and DTOs instead",
			})
		}
	}

	// Import aliases are file-scoped, while type declarations belong to the
	// package. Keep both scopes so aliases declared in another API file resolve.
	for _, source := range sources {
		domainImports := publicAPIDomainImports(modulePath, importerRel, source, fset, &violations)
		importsByFile[source.parsed] = domainImports

		for _, declaration := range source.parsed.Decls {
			general, ok := declaration.(*ast.GenDecl)
			if !ok || general.Tok != token.TYPE {
				continue
			}
			for _, rawSpec := range general.Specs {
				spec, ok := rawSpec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				definitions[spec.Name.Name] = publicAPITypeDefinition{
					expression:    spec.Type,
					typeParams:    spec.TypeParams,
					domainImports: domainImports,
				}
			}
		}
	}

	pathByTokenFile := make(map[string]string)
	for _, source := range sources {
		pathByTokenFile[fset.Position(source.parsed.Package).Filename] = source.path
	}
	seenReferences := make(map[string]bool)
	addReferences := func(references []publicAPIDomainReference) {
		for _, reference := range references {
			position := fset.Position(reference.position)
			relativePath := pathByTokenFile[position.Filename]
			line := position.Line
			key := relativePath + ":" + strconv.Itoa(line) + ":" + reference.importPath + "." + reference.typeName
			if seenReferences[key] {
				continue
			}
			seenReferences[key] = true
			violations = append(violations, violation{
				file:   relativePath,
				line:   line,
				from:   modulePath + "/" + importerRel,
				to:     reference.importPath + "." + reference.typeName,
				reason: "exported api declarations must not expose Domain types, including through package-local aliases or private interfaces; map them to API-owned DTOs",
			})
		}
	}

	for _, source := range sources {
		domainImports := importsByFile[source.parsed]
		for _, declaration := range source.parsed.Decls {
			switch item := declaration.(type) {
			case *ast.FuncDecl:
				if item.Name.IsExported() && item.Type != nil {
					addReferences(publicAPITypeReferences(item.Type, domainImports, definitions, make(map[string]bool)))
				}

			case *ast.GenDecl:
				for _, rawSpec := range item.Specs {
					switch spec := rawSpec.(type) {
					case *ast.TypeSpec:
						if !spec.Name.IsExported() {
							continue
						}
						addReferences(publicAPIFieldListReferences(spec.TypeParams, domainImports, definitions, make(map[string]bool)))
						addReferences(publicAPITypeReferences(spec.Type, domainImports, definitions, make(map[string]bool)))

					case *ast.ValueSpec:
						exported := false
						for _, name := range spec.Names {
							if name.IsExported() {
								exported = true
								break
							}
						}
						if !exported {
							continue
						}
						addReferences(publicAPITypeReferences(spec.Type, domainImports, definitions, make(map[string]bool)))
					}
				}
			}
		}
	}

	return violations
}

func publicAPIDomainImports(
	modulePath string,
	importerRel string,
	source publicAPISourceFile,
	fset *token.FileSet,
	violations *[]violation,
) map[string]string {
	result := make(map[string]string)
	for _, spec := range source.parsed.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil || !strings.HasPrefix(importPath, modulePath+"/") {
			continue
		}

		targetRel := strings.TrimPrefix(importPath, modulePath+"/")
		target, ok := classifyModule(targetRel)
		if !ok || target.layer != "domain" {
			continue
		}

		alias := importPath[strings.LastIndex(importPath, "/")+1:]
		if spec.Name != nil {
			switch spec.Name.Name {
			case "_":
				continue
			case ".":
				*violations = append(*violations, violation{
					file:   source.path,
					line:   fset.Position(spec.Pos()).Line,
					from:   modulePath + "/" + importerRel,
					to:     importPath,
					reason: "public api packages must not dot-import Domain packages; keep Domain references explicit and auditable",
				})
				continue
			default:
				alias = spec.Name.Name
			}
		}
		result[alias] = importPath
	}
	return result
}

func publicAPITypeReferences(
	expression ast.Expr,
	domainImports map[string]string,
	definitions map[string]publicAPITypeDefinition,
	seen map[string]bool,
) []publicAPIDomainReference {
	if expression == nil {
		return nil
	}
	var result []publicAPIDomainReference
	appendFields := func(fields *ast.FieldList) {
		result = append(result, publicAPIFieldListReferences(fields, domainImports, definitions, seen)...)
	}

	switch item := expression.(type) {
	case *ast.Ident:
		if definition, ok := definitions[item.Name]; ok && !seen[item.Name] {
			seen[item.Name] = true
			result = append(result, publicAPIFieldListReferences(
				definition.typeParams, definition.domainImports, definitions, seen,
			)...)
			result = append(result, publicAPITypeReferences(
				definition.expression, definition.domainImports, definitions, seen,
			)...)
			delete(seen, item.Name)
		}

	case *ast.SelectorExpr:
		if packageName, ok := item.X.(*ast.Ident); ok {
			if importPath, imported := domainImports[packageName.Name]; imported {
				result = append(result, publicAPIDomainReference{
					importPath: importPath,
					typeName:   item.Sel.Name,
					position:   item.Pos(),
				})
			}
		}

	case *ast.StarExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
	case *ast.ArrayType:
		result = append(result, publicAPITypeReferences(item.Elt, domainImports, definitions, seen)...)
	case *ast.MapType:
		result = append(result, publicAPITypeReferences(item.Key, domainImports, definitions, seen)...)
		result = append(result, publicAPITypeReferences(item.Value, domainImports, definitions, seen)...)
	case *ast.ChanType:
		result = append(result, publicAPITypeReferences(item.Value, domainImports, definitions, seen)...)
	case *ast.Ellipsis:
		result = append(result, publicAPITypeReferences(item.Elt, domainImports, definitions, seen)...)
	case *ast.ParenExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
	case *ast.IndexExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
		result = append(result, publicAPITypeReferences(item.Index, domainImports, definitions, seen)...)
	case *ast.IndexListExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
		for _, index := range item.Indices {
			result = append(result, publicAPITypeReferences(index, domainImports, definitions, seen)...)
		}
	case *ast.FuncType:
		appendFields(item.TypeParams)
		appendFields(item.Params)
		appendFields(item.Results)
	case *ast.StructType:
		if item.Fields != nil {
			for _, field := range item.Fields.List {
				result = append(result, publicAPITypeReferences(field.Type, domainImports, definitions, seen)...)
			}
		}
	case *ast.InterfaceType:
		if item.Methods != nil {
			for _, method := range item.Methods.List {
				result = append(result, publicAPITypeReferences(method.Type, domainImports, definitions, seen)...)
			}
		}
	case *ast.UnaryExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
	case *ast.BinaryExpr:
		result = append(result, publicAPITypeReferences(item.X, domainImports, definitions, seen)...)
		result = append(result, publicAPITypeReferences(item.Y, domainImports, definitions, seen)...)
	}
	return result
}

func publicAPIFieldListReferences(
	fields *ast.FieldList,
	domainImports map[string]string,
	definitions map[string]publicAPITypeDefinition,
	seen map[string]bool,
) []publicAPIDomainReference {
	if fields == nil {
		return nil
	}
	var result []publicAPIDomainReference
	for _, field := range fields.List {
		result = append(result, publicAPITypeReferences(field.Type, domainImports, definitions, seen)...)
	}
	return result
}
