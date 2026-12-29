package config

import ("os"; "path/filepath"; "testing")
func TestSecretFileTakesPrecedence(t *testing.T) {
 t.Setenv("AUTH_DATABASE_URL","postgres://legacy")
 p:=filepath.Join(t.TempDir(),"auth-url")
 if err:=os.WriteFile(p,[]byte("postgres://file-backed\n"),0600);err!=nil{t.Fatal(err)}
 t.Setenv("AUTH_DATABASE_URL_FILE",p)
 got,err:=envValueOrFile("AUTH_DATABASE_URL","AUTH_DATABASE_URL_FILE")
 if err!=nil{t.Fatal(err)}
 if got!="postgres://file-backed"{t.Fatalf("got %q",got)}
}
func TestMissingSecretFileFailsClosed(t *testing.T) {
 t.Setenv("AUTH_DATABASE_URL","postgres://legacy")
 t.Setenv("AUTH_DATABASE_URL_FILE",filepath.Join(t.TempDir(),"missing"))
 if _,err:=envValueOrFile("AUTH_DATABASE_URL","AUTH_DATABASE_URL_FILE");err==nil{t.Fatal("expected error")}
}
