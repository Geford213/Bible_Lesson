package database

import (
 "testing"

 "github.com/jackc/pgx/v5/pgxpool"
)

func TestValidateRoleIdentity(t *testing.T) {
	tests := []struct {
		name string
		current string
		bypass bool
		super bool
		expected string
		expectBypass bool
		wantErr bool
	}{
		{name:"runtime least privilege",current:"lessons_runtime",expected:"lessons_runtime"},
		{name:"system bypass role",current:"lessons_system",bypass:true,expected:"lessons_system",expectBypass:true},
		{name:"wrong shared role",current:"bible_runtime",expected:"lessons_runtime",wantErr:true},
		{name:"runtime unexpectedly bypasses RLS",current:"lessons_runtime",bypass:true,expected:"lessons_runtime",wantErr:true},
		{name:"system role does not bypass RLS",current:"lessons_system",expected:"lessons_system",expectBypass:true,wantErr:true},
		{name:"superuser always rejected",current:"lessons_system",bypass:true,super:true,expected:"lessons_system",expectBypass:true,wantErr:true},
	}
	for _,tc:=range tests{
		t.Run(tc.name,func(t *testing.T){
			err:=validateRoleIdentity(tc.current,tc.bypass,tc.super,tc.expected,tc.expectBypass)
			if (err!=nil)!=tc.wantErr{t.Fatalf("validateRoleIdentity() error = %v, wantErr %t",err,tc.wantErr)}
		})
	}
}

func TestConfigurePoolConfigUsesLessonsSearchPath(t *testing.T) {
	cfg, err := pgxpool.ParseConfig("postgres://lessons_runtime:password@localhost:5432/tele_arch?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}

	configurePoolConfig(cfg, 12)

	if got := cfg.ConnConfig.RuntimeParams["search_path"]; got != "pg_catalog, lessons" {
		t.Fatalf("search_path = %q, want %q", got, "pg_catalog, lessons")
	}
	if cfg.MaxConns != 12 || cfg.MinConns != 1 {
		t.Fatalf("unexpected pool limits: max=%d min=%d", cfg.MaxConns, cfg.MinConns)
	}
}
