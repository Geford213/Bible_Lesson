package database

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strconv"

	"github.com/Quantum103/Tele_arch/user-service/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Pools struct { Runtime *pgxpool.Pool; System *pgxpool.Pool }
func (p *Pools) Close(){ if p==nil{return}; if p.Runtime!=nil{p.Runtime.Close()};if p.System!=nil{p.System.Close()} }

func Open(ctx context.Context,cfg config.DatabaseConfig)(*Pools,error){
	if cfg.MaxConns<2{return nil,fmt.Errorf("DATABASE_MAX_CONNS must be at least 2")}
	sysMax:=cfg.MaxConns/3;if sysMax<1{sysMax=1};runMax:=cfg.MaxConns-sysMax
	sysMin:=cfg.MinConns/3;runMin:=cfg.MinConns-sysMin;if runMin>runMax{sysMin+=runMin-runMax;runMin=runMax}
	runCfg:=cfg;runCfg.MaxConns=runMax;runCfg.MinConns=runMin
	sysCfg:=cfg;sysCfg.User=cfg.SystemUser;sysCfg.Password=cfg.SystemPassword;sysCfg.MaxConns=sysMax;sysCfg.MinConns=sysMin
	runtime,err:=openPool(ctx,runCfg);if err!=nil{return nil,fmt.Errorf("open bible_runtime pool: %w",err)}
	system,err:=openPool(ctx,sysCfg);if err!=nil{runtime.Close();return nil,fmt.Errorf("open bible_system pool: %w",err)}
	return &Pools{Runtime:runtime,System:system},nil
}
func openPool(ctx context.Context,cfg config.DatabaseConfig)(*pgxpool.Pool,error){
	u:=url.URL{Scheme:"postgres",User:url.UserPassword(cfg.User,cfg.Password),Host:net.JoinHostPort(cfg.Host,strconv.Itoa(int(cfg.Port))),Path:"/"+cfg.Name}
	q:=url.Values{};q.Set("sslmode",cfg.SSLMode);u.RawQuery=q.Encode()
	pc,err:=pgxpool.ParseConfig(u.String());if err!=nil{return nil,err};pc.MaxConns=cfg.MaxConns;pc.MinConns=cfg.MinConns;pc.ConnConfig.ConnectTimeout=cfg.ConnectTimeout
	p,err:=pgxpool.NewWithConfig(ctx,pc);if err!=nil{return nil,err};if err=p.Ping(ctx);err!=nil{p.Close();return nil,err}
 expectedBypass:=cfg.User=="user_system"
 if err=verifyRoleIdentity(ctx,p,cfg.User,expectedBypass);err!=nil{p.Close();return nil,err}
 return p,nil
}

func verifyRoleIdentity(ctx context.Context,pool *pgxpool.Pool,expectedRole string,expectBypass bool)error{
 var current string
 var bypass,super bool
 if err:=pool.QueryRow(ctx,`
  SELECT current_user, r.rolbypassrls, r.rolsuper
  FROM pg_roles r WHERE r.rolname=current_user
 `).Scan(&current,&bypass,&super);err!=nil{return fmt.Errorf("inspect PostgreSQL role: %w",err)}
 return validateRoleIdentity(current,bypass,super,expectedRole,expectBypass)
}

func validateRoleIdentity(current string,bypass,super bool,expectedRole string,expectBypass bool)error{
 if current!=expectedRole||bypass!=expectBypass||super{
  return fmt.Errorf("PostgreSQL role mismatch: expected %s with BYPASSRLS=%t and NOSUPERUSER (got %s, BYPASSRLS=%t, SUPERUSER=%t)",expectedRole,expectBypass,current,bypass,super)
 }
 return nil
}
