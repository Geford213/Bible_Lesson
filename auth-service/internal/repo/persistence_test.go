package repo

import "testing"

func TestValidateAuthRoleIdentity(t *testing.T) {
	tests:=[]struct{name,current string;bypass,super,wantErr bool}{
		{name:"dedicated runtime role",current:"auth_runtime"},
		{name:"shared bible role rejected",current:"bible_runtime",wantErr:true},
		{name:"bypass role rejected",current:"auth_runtime",bypass:true,wantErr:true},
		{name:"superuser rejected",current:"auth_runtime",super:true,wantErr:true},
	}
	for _,tc:=range tests{
		t.Run(tc.name,func(t *testing.T){
			err:=validateAuthRoleIdentity(tc.current,tc.bypass,tc.super)
			if (err!=nil)!=tc.wantErr{t.Fatalf("validateAuthRoleIdentity() error = %v, wantErr %t",err,tc.wantErr)}
		})
	}
}
