package database

import (
 "context"
 "fmt"
 "time"
 "github.com/jackc/pgx/v5/pgxpool"
)

func OpenPool(ctx context.Context,dsn string,maxConnections int32,expectedRole string,expectBypass bool)(*pgxpool.Pool,error){
 cfg,err:=pgxpool.ParseConfig(dsn);if err!=nil{return nil,fmt.Errorf("parse PostgreSQL DSN: %w",err)}
 configurePoolConfig(cfg,maxConnections)
 pool,err:=pgxpool.NewWithConfig(ctx,cfg);if err!=nil{return nil,fmt.Errorf("create PostgreSQL pool: %w",err)}
 pingCtx,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
 if err:=pool.Ping(pingCtx);err!=nil{pool.Close();return nil,fmt.Errorf("ping PostgreSQL: %w",err)}
 if err:=verifyRoleIdentity(pingCtx,pool,expectedRole,expectBypass);err!=nil{pool.Close();return nil,err}
 return pool,nil
}

func configurePoolConfig(cfg *pgxpool.Config,maxConnections int32){
 cfg.MaxConns=maxConnections
 cfg.MinConns=1
 cfg.MaxConnLifetime=30*time.Minute
 cfg.MaxConnIdleTime=5*time.Minute
 if cfg.ConnConfig.RuntimeParams==nil {cfg.ConnConfig.RuntimeParams=make(map[string]string)}
 cfg.ConnConfig.RuntimeParams["search_path"]="pg_catalog, lessons"
}

func verifyRoleIdentity(ctx context.Context,pool *pgxpool.Pool,expectedRole string,expectBypass bool)error{
 var current string
 var bypass,super bool
 if err:=pool.QueryRow(ctx,`
  SELECT current_user, r.rolbypassrls, r.rolsuper
  FROM pg_roles r WHERE r.rolname=current_user
 `).Scan(&current,&bypass,&super);err!=nil{return fmt.Errorf("inspect Lessons PostgreSQL role: %w",err)}
 return validateRoleIdentity(current,bypass,super,expectedRole,expectBypass)
}

func validateRoleIdentity(current string,bypass,super bool,expectedRole string,expectBypass bool)error{
 if current!=expectedRole||bypass!=expectBypass||super{
  return fmt.Errorf("Lessons PostgreSQL role mismatch: expected %s with BYPASSRLS=%t and NOSUPERUSER (got %s, BYPASSRLS=%t, SUPERUSER=%t)",expectedRole,expectBypass,current,bypass,super)
 }
 return nil
}
