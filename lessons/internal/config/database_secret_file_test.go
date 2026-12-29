package config

import ("os"; "path/filepath"; "testing")
func TestSecretFileTakesPrecedence(t *testing.T) {
 t.Setenv("LESSONS_DATABASE_URL","postgres://legacy")
 p:=filepath.Join(t.TempDir(),"lessons-url")
 if err:=os.WriteFile(p,[]byte("postgres://file-backed\n"),0600);err!=nil{t.Fatal(err)}
 t.Setenv("LESSONS_DATABASE_URL_FILE",p)
 got,err:=envValueOrFile("LESSONS_DATABASE_URL","LESSONS_DATABASE_URL_FILE")
 if err!=nil{t.Fatal(err)}
 if got!="postgres://file-backed"{t.Fatalf("got %q",got)}
}
func TestMissingSecretFileFailsClosed(t *testing.T) {
 t.Setenv("LESSONS_DATABASE_URL","postgres://legacy")
 t.Setenv("LESSONS_DATABASE_URL_FILE",filepath.Join(t.TempDir(),"missing"))
 if _,err:=envValueOrFile("LESSONS_DATABASE_URL","LESSONS_DATABASE_URL_FILE");err==nil{t.Fatal("expected error")}
}
