package config

import ("os"; "path/filepath"; "testing")
func TestSecretFileTakesPrecedence(t *testing.T) {
 t.Setenv("DATABASE_PASSWORD","legacy")
 p:=filepath.Join(t.TempDir(),"db-password")
 if err:=os.WriteFile(p,[]byte("file-backed-password\n"),0600);err!=nil{t.Fatal(err)}
 t.Setenv("DATABASE_PASSWORD_FILE",p)
 got,err:=envValueOrFile("DATABASE_PASSWORD","DATABASE_PASSWORD_FILE")
 if err!=nil{t.Fatal(err)}
 if got!="file-backed-password"{t.Fatalf("got %q",got)}
}
func TestMissingSecretFileFailsClosed(t *testing.T) {
 t.Setenv("DATABASE_PASSWORD","legacy")
 t.Setenv("DATABASE_PASSWORD_FILE",filepath.Join(t.TempDir(),"missing"))
 if _,err:=envValueOrFile("DATABASE_PASSWORD","DATABASE_PASSWORD_FILE");err==nil{t.Fatal("expected error")}
}
