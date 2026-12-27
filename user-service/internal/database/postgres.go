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
	sysCfg:=cfg;sysCfg.User="bible_system";sysCfg.Password=cfg.SystemPassword;sysCfg.MaxConns=sysMax;sysCfg.MinConns=sysMin
	runtime,err:=openPool(ctx,runCfg);if err!=nil{return nil,fmt.Errorf("open bible_runtime pool: %w",err)}
	system,err:=openPool(ctx,sysCfg);if err!=nil{runtime.Close();return nil,fmt.Errorf("open bible_system pool: %w",err)}
	return &Pools{Runtime:runtime,System:system},nil
}
func openPool(ctx context.Context,cfg config.DatabaseConfig)(*pgxpool.Pool,error){
	u:=url.URL{Scheme:"postgres",User:url.UserPassword(cfg.User,cfg.Password),Host:net.JoinHostPort(cfg.Host,strconv.Itoa(int(cfg.Port))),Path:"/"+cfg.Name}
	q:=url.Values{};q.Set("sslmode",cfg.SSLMode);u.RawQuery=q.Encode()
	pc,err:=pgxpool.ParseConfig(u.String());if err!=nil{return nil,err};pc.MaxConns=cfg.MaxConns;pc.MinConns=cfg.MinConns;pc.ConnConfig.ConnectTimeout=cfg.ConnectTimeout
	p,err:=pgxpool.NewWithConfig(ctx,pc);if err!=nil{return nil,err};if err=p.Ping(ctx);err!=nil{p.Close();return nil,err};return p,nil
}
