package database

import (
 "context"
 "fmt"
 "time"
 "github.com/jackc/pgx/v5/pgxpool"
)

func OpenPool(ctx context.Context,dsn string,maxConnections int32)(*pgxpool.Pool,error){
 cfg,err:=pgxpool.ParseConfig(dsn);if err!=nil{return nil,fmt.Errorf("parse PostgreSQL DSN: %w",err)}
 cfg.MaxConns=maxConnections
 cfg.MinConns=1
 cfg.MaxConnLifetime=30*time.Minute
 cfg.MaxConnIdleTime=5*time.Minute
 pool,err:=pgxpool.NewWithConfig(ctx,cfg);if err!=nil{return nil,fmt.Errorf("create PostgreSQL pool: %w",err)}
 pingCtx,cancel:=context.WithTimeout(ctx,5*time.Second);defer cancel()
 if err:=pool.Ping(pingCtx);err!=nil{pool.Close();return nil,fmt.Errorf("ping PostgreSQL: %w",err)}
 return pool,nil
}
