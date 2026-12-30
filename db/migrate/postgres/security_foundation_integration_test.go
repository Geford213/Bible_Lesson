package postgres

import (
 "context"
 "crypto/hmac"
 "crypto/sha256"
 "encoding/base64"
 "encoding/json"
 "fmt"
 "net/url"
 "strings"
 "sync"
 "testing"
 "time"

 "github.com/Quantum103/Tele_arch/db/migrate/catalog"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgxpool"
)

const sfUserPassword="security_test_user_runtime_password"
const sfKeyPassword="security_test_key_provisioner_password"
const sfAuditPassword="security_test_audit_ingestor_password"

func TestPostgreSQLSecurityFoundation(t *testing.T) {
 env,err:=startIntegrationEnvironment(t)
 if err!=nil { if strings.Contains(err.Error(),errNoPostgresTestServer){t.Skip(err.Error())}; t.Fatal(err) }
 t.Cleanup(env.cleanup)
 ctx,cancel:=context.WithTimeout(context.Background(),90*time.Second); defer cancel()
 createSecurityRoles(t,ctx,env.admin)
 t.Cleanup(func(){cleanupSecurityRoles(t,env.admin)})
 allMigrations,err:=catalog.LoadDir("../../migrations")
 if err!=nil { t.Fatal(err) }
 migrations:=make([]catalog.Migration,0,2)
 for _,migration:=range allMigrations {
  if migration.Version==1 || migration.Version==3 {
   migrations=append(migrations,migration)
  }
 }
 if len(migrations)!=2 || migrations[0].Version!=1 || migrations[0].Name!="platform_security_foundation" || migrations[1].Version!=3 || migrations[1].Name!="platform_context_key_type_scoping" { t.Fatalf("unexpected Platform migration catalog: %#v",migrations) }
 if err:=env.newRunner(t).Up(ctx,migrations); err!=nil { t.Fatalf("apply security foundation migration: %v",err) }

 key:=make([]byte,32); for i:=range key { key[i]=byte(i+1) }
 provisioner:=connectSecurityRole(t,ctx,env.adminURL,"platform_key_provisioner",sfKeyPassword); defer provisioner.Close(context.Background())
 var inserted bool
 if err:=provisioner.QueryRow(ctx,"SELECT platform.provision_security_context_key($1,$2,NULL)","security-key-001",key).Scan(&inserted); err!=nil||!inserted { t.Fatalf("provision User context key: %t %v",inserted,err) }
 if err:=provisioner.QueryRow(ctx,"SELECT platform.provision_security_context_key($1,$2,NULL)","security-key-001",key).Scan(&inserted); err!=nil||inserted { t.Fatalf("User key provision was not idempotent: %t %v",inserted,err) }
 actorKey:=make([]byte,32); for i:=range actorKey { actorKey[i]=byte(255-i) }
 if err:=provisioner.QueryRow(ctx,"SELECT platform.provision_security_context_key($1,$2,$3::text[],NULL)","auth-actor-key-001",actorKey,[]string{"actor"}).Scan(&inserted); err!=nil||!inserted { t.Fatalf("provision Auth actor-only key: %t %v",inserted,err) }

 assertSecurityGrants(t,ctx,env.admin)
 userPool:=newSecurityPool(t,ctx,env.adminURL,"user_runtime",sfUserPassword); defer userPool.Close()
 for _,sql:=range []string{
  "SELECT key_material FROM platform.security_context_keys",
  "SELECT platform.provision_security_context_key('forged',decode(repeat('00',32),'hex'),NULL)",
  "CREATE TABLE auth.c2_probe(id integer)",
  "CREATE TABLE \"user\".c2_probe(id integer)",
  "CREATE TABLE public.c2_probe(id integer)",
  "SET ROLE auth_owner",
  "SET ROLE tele_arch_migrator",
 } { if _,err:=userPool.Exec(ctx,sql); err==nil { t.Errorf("user_runtime unexpectedly executed: %s",sql) } }

 testStudentContextBinding(t,ctx,userPool,key)
 testActorContextRevision(t,ctx,userPool,key,"security-key-001",actorKey,"auth-actor-key-001")
 testInvalidContextsAndUnsignedGUC(t,ctx,userPool,key)
 testConcurrentContexts(t,ctx,userPool,key)
 registerSystemOperation(t,ctx,env.admin)
 testRegisteredSystemOperation(t,ctx,env.adminURL,key)
 testContextSchemaResourceActionBinding(t,ctx,userPool,key)
 testRevokedSigningKey(t,ctx,env.adminURL,userPool,key)
 testAppendOnlyAudit(t,ctx,env.adminURL,env.admin)
}

func createSecurityRoles(t *testing.T,ctx context.Context,admin *pgx.Conn) {
 t.Helper()
 var count int
 if err:=admin.QueryRow(ctx,"SELECT count(*) FROM pg_catalog.pg_roles WHERE rolname=ANY($1::text[])",[]string{
  "auth_runtime","user_runtime","user_system","lessons_runtime","lessons_system","auth_owner","user_owner","lessons_owner","platform_owner","platform_context_verifier","platform_audit_writer","platform_key_provisioner","platform_audit_ingestor",
 }).Scan(&count); err!=nil { t.Fatal(err) }
 if count!=0 { t.Fatalf("security integration DB is not isolated: %d target roles already exist",count) }
 statements:=[]string{
  "CREATE ROLE auth_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD 'security_test_auth_runtime_password'",
  "CREATE ROLE user_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '"+sfUserPassword+"'",
  "CREATE ROLE user_system NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE lessons_runtime LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD 'security_test_lessons_runtime_password'",
  "CREATE ROLE lessons_system LOGIN NOSUPERUSER BYPASSRLS PASSWORD 'security_test_lessons_system_password'",
  "CREATE ROLE auth_owner NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE user_owner NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE lessons_owner NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE platform_owner NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE platform_context_verifier NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE platform_audit_writer NOLOGIN NOSUPERUSER NOBYPASSRLS",
  "CREATE ROLE platform_key_provisioner LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '"+sfKeyPassword+"'",
  "CREATE ROLE platform_audit_ingestor LOGIN NOSUPERUSER NOBYPASSRLS PASSWORD '"+sfAuditPassword+"'",
  "REVOKE CONNECT ON DATABASE tele_arch FROM PUBLIC",
  "GRANT CONNECT ON DATABASE tele_arch TO auth_runtime,user_runtime,lessons_runtime,lessons_system,tele_arch_migrator,platform_key_provisioner,platform_audit_ingestor",
  "GRANT CREATE ON DATABASE tele_arch TO tele_arch_migrator WITH GRANT OPTION",
  "GRANT USAGE,CREATE ON SCHEMA public TO tele_arch_migrator",
  "GRANT auth_owner,user_owner,lessons_owner,platform_owner,platform_context_verifier,platform_audit_writer TO tele_arch_migrator WITH ADMIN OPTION, INHERIT FALSE, SET TRUE",
 }
 for _,sql:=range statements { if _,err:=admin.Exec(ctx,sql); err!=nil { t.Fatalf("prepare security integration DB: %v SQL=%s",err,sql) } }
}

func cleanupSecurityRoles(t *testing.T,admin *pgx.Conn) {
 t.Helper()
 ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second); defer cancel()
 statements:=[]string{
  "DROP EXTENSION IF EXISTS pgcrypto CASCADE",
  "DROP SCHEMA IF EXISTS auth CASCADE",
  "DROP SCHEMA IF EXISTS \"user\" CASCADE",
  "DROP SCHEMA IF EXISTS lessons CASCADE",
  "DROP SCHEMA IF EXISTS platform CASCADE",
  "REVOKE auth_owner,user_owner,lessons_owner,platform_owner,platform_context_verifier,platform_audit_writer FROM tele_arch_migrator",
  "DROP ROLE IF EXISTS auth_runtime","DROP ROLE IF EXISTS user_runtime","DROP ROLE IF EXISTS user_system",
  "DROP ROLE IF EXISTS lessons_runtime","DROP ROLE IF EXISTS lessons_system",
  "DROP ROLE IF EXISTS auth_owner","DROP ROLE IF EXISTS user_owner","DROP ROLE IF EXISTS lessons_owner",
  "DROP ROLE IF EXISTS platform_owner","DROP ROLE IF EXISTS platform_context_verifier","DROP ROLE IF EXISTS platform_audit_writer",
  "DROP ROLE IF EXISTS platform_key_provisioner","DROP ROLE IF EXISTS platform_audit_ingestor",
 }
 for _,sql:=range statements { if _,err:=admin.Exec(ctx,sql); err!=nil { t.Errorf("cleanup security integration DB: %v SQL=%s",err,sql) } }
}

func assertSecurityGrants(t *testing.T,ctx context.Context,admin *pgx.Conn) {
 t.Helper()
 roles:=[]string{"auth_runtime","user_runtime","lessons_runtime","tele_arch_migrator","auth_owner","user_owner","lessons_owner","platform_owner","platform_context_verifier","platform_audit_writer","platform_key_provisioner","platform_audit_ingestor"}
 for _,role:=range roles {
  var login,super,bypass bool
  if err:=admin.QueryRow(ctx,"SELECT rolcanlogin,rolsuper,rolbypassrls FROM pg_catalog.pg_roles WHERE rolname=$1",role).Scan(&login,&super,&bypass); err!=nil { t.Fatal(err) }
  wantLogin:=role=="auth_runtime"||role=="user_runtime"||role=="lessons_runtime"||role=="tele_arch_migrator"||role=="platform_key_provisioner"||role=="platform_audit_ingestor"
  if login!=wantLogin||super||bypass { t.Errorf("%s unexpected flags login=%t super=%t bypass=%t",role,login,super,bypass) }
 }
 checks:=[]struct{query string;want bool}{
  {"SELECT has_schema_privilege('auth_runtime','auth','USAGE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','auth','USAGE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','auth','CREATE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','user','USAGE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','user','CREATE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','lessons','USAGE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','lessons','CREATE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','platform','USAGE')",true},
  {"SELECT has_schema_privilege('tele_arch_migrator','platform','CREATE')",true},
  {"SELECT has_schema_privilege('platform_context_verifier','platform','CREATE')",false},
  {"SELECT has_schema_privilege('platform_audit_writer','platform','CREATE')",false},
  {"SELECT has_schema_privilege('auth_runtime','user','USAGE')",false},
  {"SELECT has_schema_privilege('user_runtime','user','USAGE')",true},
  {"SELECT has_schema_privilege('user_runtime','lessons','USAGE')",false},
  {"SELECT has_schema_privilege('lessons_runtime','lessons','USAGE')",true},
  {"SELECT has_schema_privilege('lessons_runtime','auth','USAGE')",false},
  {"SELECT has_schema_privilege('user_runtime','user','CREATE')",false},
  {"SELECT has_schema_privilege('user_runtime','public','CREATE')",false},
  {"SELECT has_table_privilege('user_runtime','platform.security_context_keys','SELECT')",false},
  {"SELECT has_table_privilege('tele_arch_migrator','platform.security_context_keys','SELECT')",false},
  {"SELECT has_table_privilege('tele_arch_migrator','platform.security_context_system_operations','INSERT')",true},
  {"SELECT has_table_privilege('tele_arch_migrator','platform.security_context_system_operations','INSERT')",true},
  {"SELECT pg_catalog.pg_has_role('tele_arch_migrator','platform_context_verifier','SET')",true},
  {"SELECT pg_catalog.pg_has_role('tele_arch_migrator','platform_context_verifier','USAGE')",false},
  {"SELECT has_function_privilege('user_runtime','platform.provision_security_context_key(text,bytea,timestamp with time zone)','EXECUTE')",false},
  {"SELECT has_function_privilege('user_runtime','platform.verify_rls_context(text,text,text,text,text,text)','EXECUTE')",true},
 }
 for _,check:=range checks { var got bool; if err:=admin.QueryRow(ctx,check.query).Scan(&got); err!=nil { t.Fatal(err) }; if got!=check.want { t.Errorf("%s = %t want %t",check.query,got,check.want) } }
 owners:=[]struct{query,want string}{
  {"SELECT pg_catalog.pg_get_userbyid(relowner) FROM pg_catalog.pg_class WHERE oid='platform.security_context_keys'::regclass","platform_context_verifier"},
  {"SELECT pg_catalog.pg_get_userbyid(relowner) FROM pg_catalog.pg_class WHERE oid='platform.security_context_system_operations'::regclass","platform_context_verifier"},
  {"SELECT pg_catalog.pg_get_userbyid(relowner) FROM pg_catalog.pg_class WHERE oid='platform.audit_events'::regclass","platform_audit_writer"},
 }
 for _,check:=range owners { var got string; if err:=admin.QueryRow(ctx,check.query).Scan(&got); err!=nil { t.Fatal(err) }; if got!=check.want { t.Errorf("%s owner = %s want %s",check.query,got,check.want) } }
 for _,role:=range []string{"user_system","lessons_system"} {
  var login,bypass bool
  if err:=admin.QueryRow(ctx,"SELECT rolcanlogin,rolbypassrls FROM pg_catalog.pg_roles WHERE rolname=$1",role).Scan(&login,&bypass); err!=nil { t.Fatal(err) }
  if role=="user_system" && (login||bypass) { t.Errorf("retired User system role must be NOLOGIN/NOBYPASSRLS, got login=%t bypass=%t",login,bypass) }
  if role=="lessons_system" && (!login||!bypass) { t.Errorf("active Lessons system role must remain provisioned with its documented system capability") }
 }
}

func testStudentContextBinding(t *testing.T,ctx context.Context,pool *pgxpool.Pool,key []byte) {
 t.Helper()
 first,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }; defer first.Release()
 tx,err:=first.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid:=securityTxIdentity(t,ctx,tx)
 token:=securityToken(key,"security-key-001","user","user-service","lessons","lessons","student_answers","select","student","student-123","","","req-123","corr-123",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,token,"lessons","lessons","student_answers","select","student"); err!=nil { _=tx.Rollback(ctx); t.Fatalf("valid student context rejected: %v",err) }
 var raw []byte
 if err:=tx.QueryRow(ctx,"SELECT platform.current_rls_context('lessons','lessons','student_answers','select','student')").Scan(&raw); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
 var claims map[string]any
 if err:=json.Unmarshal(raw,&claims); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
 if claims["subject_id"]!="student-123"||claims["issuer"]!="user" { _=tx.Rollback(ctx); t.Fatalf("unexpected student claims %s",raw) }
 if err:=tx.Commit(ctx); err!=nil { t.Fatal(err) }
 assertNoContextLeak(t,ctx,first)

 second,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }; defer second.Release()
 replay,err:=second.Begin(ctx); if err!=nil { t.Fatal(err) }
 if err:=setAndVerifyContext(ctx,replay,token,"lessons","lessons","student_answers","select","student"); err==nil { _=replay.Rollback(ctx); t.Fatal("cross-backend replay accepted") }; _=replay.Rollback(ctx)
 replay,err=first.Begin(ctx); if err!=nil { t.Fatal(err) }
 if err:=setAndVerifyContext(ctx,replay,token,"lessons","lessons","student_answers","select","student"); err==nil { _=replay.Rollback(ctx); t.Fatal("cross-transaction replay accepted") }; _=replay.Rollback(ctx)
 assertNoContextLeak(t,ctx,first)
}

func testActorContextRevision(t *testing.T,ctx context.Context,pool *pgxpool.Pool,userKey []byte,userKeyID string,actorKey []byte,actorKeyID string) {
 t.Helper()
 conn,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }; defer conn.Release()
 tx,err:=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid:=securityTxIdentity(t,ctx,tx)
 bad:=securityToken(actorKey,actorKeyID,"auth","auth-service","user","user","staff_profiles","select","actor","","staff-42","","req","corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,bad,"user","user","staff_profiles","select","actor"); err==nil { _=tx.Rollback(ctx); t.Fatal("actor context without revision accepted") }; _=tx.Rollback(ctx)
 tx,err=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid=securityTxIdentity(t,ctx,tx)
 forged:=securityToken(userKey,userKeyID,"auth","auth-service","user","user","staff_profiles","select","actor","","staff-42","17","req","corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,forged,"user","user","staff_profiles","select","actor"); err==nil { _=tx.Rollback(ctx); t.Fatal("User context key was able to mint an Auth actor context") }
 _=tx.Rollback(ctx)
 tx,err=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid=securityTxIdentity(t,ctx,tx)
 good:=securityToken(actorKey,actorKeyID,"auth","auth-service","user","user","staff_profiles","select","actor","","staff-42","17","req","corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,good,"user","user","staff_profiles","select","actor"); err!=nil { _=tx.Rollback(ctx); t.Fatalf("actor context with revision rejected: %v",err) }
 var raw []byte
 if err:=tx.QueryRow(ctx,"SELECT platform.current_rls_context('user','user','staff_profiles','select','actor')").Scan(&raw); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
 var claims map[string]any
 if err:=json.Unmarshal(raw,&claims); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
 if claims["actor_staff_id"]!="staff-42"||claims["authorization_revision"]!=float64(17) { _=tx.Rollback(ctx); t.Fatalf("actor claims mismatch: %s",raw) }
 if err:=tx.Commit(ctx); err!=nil { t.Fatal(err) }
 assertNoContextLeak(t,ctx,conn)
}

func testInvalidContextsAndUnsignedGUC(t *testing.T,ctx context.Context,pool *pgxpool.Pool,key []byte) {
 t.Helper()
 cases:=[]struct{name,issuer,caller,audience string;issued,expires time.Duration;tamper bool}{
  {"wrong audience","user","user-service","user",-time.Second,time.Minute,false},
  {"wrong caller","user","auth-service","lessons",-time.Second,time.Minute,false},
  {"wrong issuer","auth","user-service","lessons",-time.Second,time.Minute,false},
  {"expired","user","user-service","lessons",-2*time.Minute,-time.Minute,false},
  {"tampered signature","user","user-service","lessons",-time.Second,time.Minute,true},
  {"unknown key","user","user-service","lessons",-time.Second,time.Minute,false},
 }
 for _,tc:=range cases {
  conn,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }
  tx,err:=conn.Begin(ctx); if err!=nil { conn.Release(); t.Fatal(err) }
  id,pid:=securityTxIdentity(t,ctx,tx); now:=time.Now(); keyID:="security-key-001"; if tc.name=="unknown key" { keyID="missing-key" }
  token:=securityToken(key,keyID,tc.issuer,tc.caller,tc.audience,"lessons","lessons","student_answers","select","student","student-9","","req","corr",id,pid,now.Add(tc.issued),now.Add(tc.expires))
  if tc.tamper { parts:=strings.Split(token,"."); if parts[1][0]=='A' { parts[1]="B"+parts[1][1:] } else { parts[1]="A"+parts[1][1:] }; token=parts[0]+"."+parts[1] }
  err=setAndVerifyContext(ctx,tx,token,"lessons","lessons","student_answers","select","student")
  _=tx.Rollback(ctx); conn.Release()
  if err==nil { t.Errorf("%s token accepted",tc.name) }
 }
 conn,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }; defer conn.Release()
 tx,err:=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 if _,err:=tx.Exec(ctx,"SELECT pg_catalog.set_config('app.rls_student_id','student-evil',true)"); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
 var raw []byte
 err=tx.QueryRow(ctx,"SELECT platform.current_rls_context('lessons','lessons','student_answers','select','student')").Scan(&raw)
 _=tx.Rollback(ctx)
 if err==nil { t.Fatal("unsigned GUC accepted as identity") }
}

func testContextSchemaResourceActionBinding(t *testing.T,ctx context.Context,pool *pgxpool.Pool,key []byte) {
 t.Helper()
 cases:=[]struct{name,audience,schema,resource,action,kind string}{
  {"wrong schema","lessons","user","student_answers","select","student"},
  {"wrong resource","lessons","lessons","student_answers_private","select","student"},
  {"wrong action","lessons","lessons","student_answers","update","student"},
 }
 for _,tc:=range cases {
  conn,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }
  tx,err:=conn.Begin(ctx); if err!=nil { conn.Release(); t.Fatal(err) }
  id,pid:=securityTxIdentity(t,ctx,tx)
  token:=securityToken(key,"security-key-001","user","user-service","lessons","lessons","student_answers","select","student","student-scope-1","","","scope-req","scope-corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
  err=setAndVerifyContext(ctx,tx,token,tc.audience,tc.schema,tc.resource,tc.action,tc.kind)
  _=tx.Rollback(ctx)
  conn.Release()
  if err==nil { t.Errorf("%s mismatch accepted",tc.name) }
 }
}

func testRevokedSigningKey(t *testing.T,ctx context.Context,adminURL string,pool *pgxpool.Pool,key []byte) {
 t.Helper()
 provisioner:=connectSecurityRole(t,ctx,adminURL,"platform_key_provisioner",sfKeyPassword)
 defer provisioner.Close(context.Background())
 if _,err:=provisioner.Exec(ctx,"SELECT platform.revoke_security_context_key($1)","security-key-001"); err!=nil {
  t.Fatalf("revoke User context key: %v",err)
 }
 conn,err:=pool.Acquire(ctx); if err!=nil { t.Fatal(err) }
 defer conn.Release()
 tx,err:=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid:=securityTxIdentity(t,ctx,tx)
 token:=securityToken(key,"security-key-001","user","user-service","lessons","lessons","student_answers","select","student","revoked-key-probe","","","revoke-req","revoke-corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,token,"lessons","lessons","student_answers","select","student"); err==nil {
  _=tx.Rollback(ctx)
  t.Fatal("revoked Platform signing key remained valid")
 }
 _=tx.Rollback(ctx)
}

func testConcurrentContexts(t *testing.T,ctx context.Context,pool *pgxpool.Pool,key []byte) {
 t.Helper()
 var wg sync.WaitGroup; errs:=make(chan error,2)
 for _,student:=range []string{"parallel-a","parallel-b"} { student:=student; wg.Add(1); go func(){
  defer wg.Done()
  conn,err:=pool.Acquire(ctx); if err!=nil { errs<-err; return }; defer conn.Release()
  tx,err:=conn.Begin(ctx); if err!=nil { errs<-err; return }
  id,pid,err:=readSecurityTxIdentity(ctx,tx); if err!=nil { _=tx.Rollback(ctx); errs<-err; return }
  token:=securityToken(key,"security-key-001","user","user-service","lessons","lessons","student_answers","select","student",student,"","","parallel-req","parallel-corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
  if err:=setAndVerifyContext(ctx,tx,token,"lessons","lessons","student_answers","select","student"); err!=nil { _=tx.Rollback(ctx); errs<-err; return }
  var raw []byte
  if err:=tx.QueryRow(ctx,"SELECT platform.current_rls_context('lessons','lessons','student_answers','select','student')").Scan(&raw); err!=nil { _=tx.Rollback(ctx); errs<-err; return }
  var claims map[string]any
  if err:=json.Unmarshal(raw,&claims); err!=nil||claims["subject_id"]!=student { _=tx.Rollback(ctx); errs<-fmt.Errorf("parallel context mismatch: %v %v",claims,err); return }
  if err:=tx.Commit(ctx); err!=nil { errs<-err }
 }() }
 wg.Wait(); close(errs); for err:=range errs { if err!=nil { t.Errorf("parallel context: %v",err) } }
}

func registerSystemOperation(t *testing.T,ctx context.Context,admin *pgx.Conn) {
 t.Helper()
 _,err:=admin.Exec(ctx,"INSERT INTO platform.security_context_system_operations(operation_code,caller,audience,schema_name,resource,action) VALUES ('privacy.erase.student','user-service','user','user','students','delete')")
 if err!=nil { t.Fatalf("register reviewed operation: %v",err) }
}
func testRegisteredSystemOperation(t *testing.T,ctx context.Context,adminURL string,key []byte) {
 t.Helper()
 conn:=connectSecurityRole(t,ctx,adminURL,"user_runtime",sfUserPassword); defer conn.Close(context.Background())
 tx,err:=conn.Begin(ctx); if err!=nil { t.Fatal(err) }
 id,pid:=securityTxIdentity(t,ctx,tx)
 token:=securityToken(key,"security-key-001","platform","user-service","user","user","students","delete","system_operation","privacy.erase.student","","","system-req","system-corr",id,pid,time.Now().Add(-time.Second),time.Now().Add(time.Minute))
 if err:=setAndVerifyContext(ctx,tx,token,"user","user","students","delete","system_operation"); err!=nil { _=tx.Rollback(ctx); t.Fatalf("registered system context rejected: %v",err) }
 if err:=tx.Commit(ctx); err!=nil { t.Fatal(err) }
}

func testAppendOnlyAudit(t *testing.T,ctx context.Context,adminURL string,admin *pgx.Conn) {
 t.Helper()
 conn:=connectSecurityRole(t,ctx,adminURL,"platform_audit_ingestor",sfAuditPassword); defer conn.Close(context.Background())
 eventID:="9fdc21da-7434-4c12-8d61-5112be820001"
 sql:="SELECT platform.append_audit_event($1::uuid,'auth',1,'staff','staff-42','req','corr','staff.password_changed','staff_account','staff-42','{}'::jsonb)"
 var inserted bool
 if err:=conn.QueryRow(ctx,sql,eventID).Scan(&inserted); err!=nil||!inserted { t.Fatalf("append audit event: %t %v",inserted,err) }
 if err:=conn.QueryRow(ctx,sql,eventID).Scan(&inserted); err!=nil||inserted { t.Fatalf("audit dedupe: %t %v",inserted,err) }
 if _,err:=conn.Exec(ctx,"SELECT * FROM platform.audit_events LIMIT 1"); err==nil { t.Fatal("audit ingestor can SELECT ledger") }
 if _,err:=conn.Exec(ctx,"INSERT INTO platform.audit_events(source_service,event_id,schema_version,actor_type,action,entity_type) VALUES ('auth',gen_random_uuid(),1,'staff','direct.write','probe')"); err==nil { t.Fatal("audit ingestor has direct INSERT") }
 for _,stmt:=range []string{"UPDATE platform.audit_events SET action='forbidden'","DELETE FROM platform.audit_events","TRUNCATE platform.audit_events"} {
  tx,err:=admin.Begin(ctx); if err!=nil { t.Fatal(err) }
  if _,err:=tx.Exec(ctx,"SET LOCAL ROLE platform_audit_writer"); err!=nil { _=tx.Rollback(ctx); t.Fatal(err) }
  if _,err:=tx.Exec(ctx,stmt); err==nil { _=tx.Rollback(ctx); t.Errorf("append-only ledger allowed: %s",stmt) }
  _=tx.Rollback(ctx)
 }
}

func securityTxIdentity(t *testing.T,ctx context.Context,tx pgx.Tx)(int64,int32) {
 t.Helper(); id,pid,err:=readSecurityTxIdentity(ctx,tx); if err!=nil { t.Fatal(err) }; return id,pid
}
func readSecurityTxIdentity(ctx context.Context,tx pgx.Tx)(int64,int32,error) {
 var id int64; var pid int32; err:=tx.QueryRow(ctx,"SELECT pg_catalog.txid_current(),pg_catalog.pg_backend_pid()").Scan(&id,&pid); return id,pid,err
}
func setAndVerifyContext(ctx context.Context,tx pgx.Tx,token,audience,schema,resource,action,kind string)error {
 if _,err:=tx.Exec(ctx,"SELECT pg_catalog.set_config('app.rls_context',$1,true)",token); err!=nil { return err }
 var claims []byte; return tx.QueryRow(ctx,"SELECT platform.verify_rls_context($1,$2,$3,$4,$5,$6)",token,audience,schema,resource,action,kind).Scan(&claims)
}
func assertNoContextLeak(t *testing.T,ctx context.Context,conn *pgxpool.Conn) {
 t.Helper(); var value string
 if err:=conn.QueryRow(ctx,"SELECT COALESCE(pg_catalog.current_setting('app.rls_context',true),'')").Scan(&value); err!=nil { t.Fatal(err) }
 if value!="" { t.Fatalf("transaction-local context leaked: %q",value) }
}
func securityToken(key []byte,keyID,issuer,caller,audience,schema,resource,action,kind,subject,actor,revision,request,corr string,txID int64,pid int32,issued,expires time.Time)string {
 fields:=[]string{"v1",keyID,issuer,caller,audience,schema,resource,action,kind,subject,actor,revision,request,corr,fmt.Sprintf("%d",txID),fmt.Sprintf("%d",pid),"nonce-security-0123456789ab",fmt.Sprintf("%d",issued.Unix()),fmt.Sprintf("%d",expires.Unix())}
 payload:=[]byte(strings.Join(fields,"|")); mac:=hmac.New(sha256.New,key); _,_=mac.Write(payload)
 return base64.RawURLEncoding.EncodeToString(payload)+"."+base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}
func newSecurityPool(t *testing.T,ctx context.Context,adminURL,role,password string)*pgxpool.Pool {
 t.Helper(); config,err:=pgxpool.ParseConfig(securityRoleURL(t,adminURL,role,password)); if err!=nil { t.Fatal(err) }
 config.MaxConns=2; pool,err:=pgxpool.NewWithConfig(ctx,config); if err!=nil { t.Fatal(err) }
 if err:=pool.Ping(ctx); err!=nil { pool.Close(); t.Fatalf("ping %s: %v",role,err) }; return pool
}
func connectSecurityRole(t *testing.T,ctx context.Context,adminURL,role,password string)*pgx.Conn {
 t.Helper(); conn,err:=pgx.Connect(ctx,securityRoleURL(t,adminURL,role,password)); if err!=nil { t.Fatalf("connect as %s: %v",role,err) }; return conn
}
func securityRoleURL(t *testing.T,adminURL,role,password string)string {
 t.Helper(); parsed,err:=url.Parse(adminURL); if err!=nil { t.Fatal(err) }
 parsed.User=url.UserPassword(role,password); parsed.Path="/tele_arch"; return parsed.String()
}
