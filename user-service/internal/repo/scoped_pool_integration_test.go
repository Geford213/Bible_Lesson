package repository

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// This optional integration test uses a single pooled PostgreSQL connection to
// verify that transaction-local RLS context cannot survive COMMIT or ROLLBACK.
// Set TEST_DATABASE_URL to a disposable database to enable it.
func TestStudentRLSContextDoesNotLeakAcrossPooledTransactions(t *testing.T) {
	dsn:=strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	if dsn==""{t.Skip("TEST_DATABASE_URL is not configured")}
	cfg,err:=pgxpool.ParseConfig(dsn);if err!=nil{t.Fatalf("parse TEST_DATABASE_URL: %v",err)}
	cfg.MaxConns=1
	cfg.MinConns=1
	pool,err:=pgxpool.NewWithConfig(context.Background(),cfg);if err!=nil{t.Fatalf("open test PostgreSQL pool: %v",err)}
	defer pool.Close()
	ctx,cancel:=context.WithTimeout(context.Background(),10*time.Second);defer cancel()
	if err:=pool.Ping(ctx);err!=nil{t.Fatalf("ping test PostgreSQL: %v",err)}
	scoped:=newScopedPoolWithPools(pool,pool)
	assertCleared:=func(stage string){
		t.Helper()
		var studentID,telegramID string
		err:=pool.QueryRow(ctx,"SELECT COALESCE(current_setting('app.rls_student_id',true),''), COALESCE(current_setting('app.rls_telegram_id',true),'')").Scan(&studentID,&telegramID)
		if err!=nil{t.Fatalf("%s: inspect transaction-local GUCs: %v",stage,err)}
		if studentID!=""||telegramID!=""{t.Fatalf("%s: RLS GUC leaked across transaction boundary: student=%q telegram=%q",stage,studentID,telegramID)}
	}
	if _,err:=scoped.Exec(withStudentRLS(ctx,701),"SELECT 1");err!=nil{t.Fatalf("scoped committed statement: %v",err)}
	assertCleared("after commit")
	if _,err:=scoped.Exec(withTelegramRLS(ctx,9001),"SELECT 1/0");err==nil{t.Fatal("expected statement error to force rollback")}
	assertCleared("after rollback")
}
