package database

import "testing"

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
		{name:"runtime least privilege",current:"user_runtime",expected:"user_runtime"},
		{name:"system bypass role",current:"user_system",bypass:true,expected:"user_system",expectBypass:true},
		{name:"wrong shared role",current:"bible_runtime",expected:"user_runtime",wantErr:true},
		{name:"runtime unexpectedly bypasses RLS",current:"user_runtime",bypass:true,expected:"user_runtime",wantErr:true},
		{name:"system role does not bypass RLS",current:"user_system",expected:"user_system",expectBypass:true,wantErr:true},
		{name:"superuser always rejected",current:"user_system",bypass:true,super:true,expected:"user_system",expectBypass:true,wantErr:true},
	}
	for _,tc:=range tests{
		t.Run(tc.name,func(t *testing.T){
			err:=validateRoleIdentity(tc.current,tc.bypass,tc.super,tc.expected,tc.expectBypass)
			if (err!=nil)!=tc.wantErr{t.Fatalf("validateRoleIdentity() error = %v, wantErr %t",err,tc.wantErr)}
		})
	}
}
