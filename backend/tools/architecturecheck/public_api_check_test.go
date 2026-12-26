package main

import (
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

func parsePublicAPITestFile(t *testing.T, fset *token.FileSet, name, source string) publicAPISourceFile {
	t.Helper()
	parsed, err := parser.ParseFile(fset, name, source, parser.AllErrors)
	if err != nil {
		t.Fatalf("parse test source: %v", err)
	}
	return publicAPISourceFile{path: name, parsed: parsed}
}

func runPublicAPICheck(t *testing.T, fset *token.FileSet, sources ...publicAPISourceFile) []violation {
	t.Helper()
	return checkPublicAPIPackage(
		"example.test/backend",
		"internal/modules/orders/api",
		sources,
		fset,
	)
}

func TestPublicAPIRejectsDomainThroughPrivateInterfacesAndAliases(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "api.go", `package api

import (
	"context"
	ordersdomain "example.test/backend/internal/modules/orders/domain"
)

type privateOrder ordersdomain.Order
type internalReader interface {
	Read(context.Context) (privateOrder, error)
}

type Reader interface {
	Get(context.Context) (privateOrder, error)
}

func NewReader(reader internalReader) Reader {
	return nil
}
`)
	violations := runPublicAPICheck(t, fset, source)
	if len(violations) == 0 {
		t.Fatalf("expected a Domain leak reachable through the public interface and constructor, got %#v", violations)
	}
	for _, item := range violations {
		if !strings.Contains(item.reason, "must not expose Domain types") {
			t.Errorf("unexpected violation: %#v", item)
		}
	}
}

func TestPublicAPIResolvesPrivateTypesDeclaredInAnotherFile(t *testing.T) {
	fset := token.NewFileSet()
	types := parsePublicAPITestFile(t, fset, "types.go", `package api

import (
	"context"
	ordersdomain "example.test/backend/internal/modules/orders/domain"
)

type privateReader interface {
	Read(context.Context) (ordersdomain.Order, error)
}
`)
	api := parsePublicAPITestFile(t, fset, "service.go", `package api

func NewService(reader privateReader) Service {
	return nil
}
`)
	violations := runPublicAPICheck(t, fset, types, api)
	if len(violations) == 0 {
		t.Fatal("expected cross-file private interface to expose a Domain type")
	}
	if violations[0].file != "types.go" {
		t.Fatalf("expected the Domain declaration location, got %#v", violations[0])
	}
}

func TestPublicAPIAllowsDomainOnlyInsidePrivateImplementationBodies(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "api.go", `package api

import ordersdomain "example.test/backend/internal/modules/orders/domain"

type DTO struct {
	ID int64
}

func Map(value DTO) DTO {
	_ = ordersdomain.Normalize
	return value
}
`)
	if violations := runPublicAPICheck(t, fset, source); len(violations) != 0 {
		t.Fatalf("private implementation detail was incorrectly treated as an API leak: %#v", violations)
	}
}

func TestPublicAPIDisallowsDomainDotImports(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "api.go", `package api

import . "example.test/backend/internal/modules/orders/domain"

func NewValue() int { return 1 }
`)
	violations := runPublicAPICheck(t, fset, source)
	if len(violations) != 1 || !strings.Contains(violations[0].reason, "dot-import") {
		t.Fatalf("expected dot-import violation, got %#v", violations)
	}
}

func TestPublicAPIAllowsStableDomainErrorValueAliases(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "errors.go", `package api

import ordersdomain "example.test/backend/internal/modules/orders/domain"

var ErrNotFound = ordersdomain.ErrNotFound
`)
	if violations := runPublicAPICheck(t, fset, source); len(violations) != 0 {
		t.Fatalf("stable error sentinel value was incorrectly treated as a Domain type leak: %#v", violations)
	}
}


func TestPublicAPIRejectsDatabaseDriverImports(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "api.go", `package api

import "github.com/jackc/pgx/v5"

type Transaction pgx.Tx
`)
	violations := runPublicAPICheck(t, fset, source)
	if len(violations) != 1 {
		t.Fatalf("expected a database driver import violation, got %#v", violations)
	}
	if !strings.Contains(violations[0].reason, "database drivers") {
		t.Fatalf("unexpected public API boundary reason: %#v", violations[0])
	}
}

func TestPublicAPIRejectsLocalPersistenceAdapterImports(t *testing.T) {
	fset := token.NewFileSet()
	source := parsePublicAPITestFile(t, fset, "api.go", `package api

import postgresadapter "example.test/backend/internal/modules/orders/adapters/postgres"

type Service struct {
	store *postgresadapter.Store
}
`)
	violations := runPublicAPICheck(t, fset, source)
	if len(violations) != 1 {
		t.Fatalf("expected a local persistence adapter import violation, got %#v", violations)
	}
	if !strings.Contains(violations[0].reason, "persistence adapters") {
		t.Fatalf("unexpected public API boundary reason: %#v", violations[0])
	}
}
