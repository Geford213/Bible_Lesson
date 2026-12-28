package config

import (
 "encoding/base64"
 "fmt"
 "net"
 "os"
 "strconv"
 "strings"
 "time"

 "github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)
type Config struct{
 HTTPAddr string
 TelegramBotUsername string
 InternalServiceTokens map[string]string
 AuthServiceToken string
 LessonsServiceToken string
 InternalServiceToken string // deprecated; not used for internal authentication
 AuthServiceURL string
 LessonsServiceURL string
 CookieSecure bool
 TrustedProxyCIDRs []*net.IPNet
 Database DatabaseConfig
 ReferralHMACKey []byte
 ReadTimeout,ReadHeaderTimeout,WriteTimeout,IdleTimeout time.Duration
}
type DatabaseConfig struct{
 Host string
 Port uint16
 Name,User,SystemUser,Password,SystemPassword,SSLMode string
 ConnectTimeout time.Duration
 MaxConns,MinConns int32
}
func Load()(Config,error){
 var c Config
 c.HTTPAddr=env("USER_SERVICE_HTTP_ADDR",":8082")
 c.TelegramBotUsername=strings.TrimPrefix(env("TELEGRAM_BOT_USERNAME",""),"@")
 c.InternalServiceTokens=map[string]string{
  "lessons": strings.TrimSpace(os.Getenv("USER_TOKEN_LESSONS")),
  "lessons_bot": strings.TrimSpace(os.Getenv("USER_TOKEN_LESSONS_BOT")),
  "notifications_bot": strings.TrimSpace(os.Getenv("USER_TOKEN_NOTIFICATIONS_BOT")),
 }
 if e:=servicehttp.ValidateInternalServiceTokens(c.InternalServiceTokens);e!=nil{return c,fmt.Errorf("User Service inbound peer credentials: %w",e)}
 c.AuthServiceToken=strings.TrimSpace(os.Getenv("AUTH_SERVICE_TOKEN"))
 c.LessonsServiceToken=strings.TrimSpace(os.Getenv("LESSONS_SERVICE_TOKEN"))
 allPeerTokens:=map[string]string{
  "inbound:lessons":c.InternalServiceTokens["lessons"],
  "inbound:lessons_bot":c.InternalServiceTokens["lessons_bot"],
  "inbound:notifications_bot":c.InternalServiceTokens["notifications_bot"],
  "outbound:auth-service":c.AuthServiceToken,
  "outbound:lessons":c.LessonsServiceToken,
 }
 if e:=servicehttp.ValidateInternalServiceTokens(allPeerTokens);e!=nil{return c,fmt.Errorf("User Service peer credentials must all be strong and unique: %w",e)}
 c.AuthServiceURL=strings.TrimRight(env("AUTH_SERVICE_URL","http://auth-service:8081"),"/")
 c.LessonsServiceURL=strings.TrimRight(os.Getenv("LESSONS_SERVICE_URL"),"/")
 c.CookieSecure=env("COOKIE_SECURE","true")=="true"
 c.ReadTimeout=15*time.Second;c.ReadHeaderTimeout=5*time.Second;c.WriteTimeout=30*time.Second;c.IdleTimeout=60*time.Second
 if raw:=strings.TrimSpace(os.Getenv("TRUSTED_PROXY_CIDRS"));raw!=""{for _,part:=range strings.Split(raw,","){_,n,e:=net.ParseCIDR(strings.TrimSpace(part));if e!=nil{return c,fmt.Errorf("invalid TRUSTED_PROXY_CIDRS: %w",e)};c.TrustedProxyCIDRs=append(c.TrustedProxyCIDRs,n)}}
 c.Database.Host=strings.TrimSpace(os.Getenv("DATABASE_HOST"))
 c.Database.Name=strings.TrimSpace(os.Getenv("DATABASE_NAME"))
 c.Database.User=env("DATABASE_USER","user_runtime")
 c.Database.SystemUser=env("DATABASE_SYSTEM_USER","user_system")
 password, fileErr := envValueOrFile("DATABASE_PASSWORD","DATABASE_PASSWORD_FILE")
 if fileErr != nil { return c, fmt.Errorf("load DATABASE_PASSWORD: %w",fileErr) }
 systemPassword, fileErr := envValueOrFile("DATABASE_SYSTEM_PASSWORD","DATABASE_SYSTEM_PASSWORD_FILE")
 if fileErr != nil { return c, fmt.Errorf("load DATABASE_SYSTEM_PASSWORD: %w",fileErr) }
 c.Database.Password=password
 c.Database.SystemPassword=systemPassword
 c.Database.SSLMode=env("DATABASE_SSLMODE","disable")
 if c.Database.Host==""||c.Database.Name==""||c.Database.User==""||c.Database.Password==""{return c,fmt.Errorf("DATABASE_HOST, DATABASE_NAME, DATABASE_USER and DATABASE_PASSWORD are required")}
 if c.Database.User!="user_runtime"{return c,fmt.Errorf("DATABASE_USER must be user_runtime")};if c.Database.SystemUser!="user_system"{return c,fmt.Errorf("DATABASE_SYSTEM_USER must be user_system")};if c.Database.User==c.Database.SystemUser{return c,fmt.Errorf("runtime and system PostgreSQL users must differ")}
 if c.Database.SystemPassword==""||c.Database.SystemPassword==c.Database.Password{return c,fmt.Errorf("DATABASE_SYSTEM_PASSWORD must be set and differ from DATABASE_PASSWORD")}
 port,e:=strconv.Atoi(env("DATABASE_PORT","5432"));if e!=nil||port<1||port>65535{return c,fmt.Errorf("invalid DATABASE_PORT")};c.Database.Port=uint16(port)
 switch c.Database.SSLMode{case "disable","allow","prefer","require","verify-ca","verify-full":default:return c,fmt.Errorf("invalid DATABASE_SSLMODE")}
 c.Database.ConnectTimeout=5*time.Second;c.Database.MaxConns=10;c.Database.MinConns=1
 if v:=os.Getenv("DATABASE_MAX_CONNS");v!=""{n,e:=strconv.Atoi(v);if e!=nil||n<2||n>1000{return c,fmt.Errorf("invalid DATABASE_MAX_CONNS")};c.Database.MaxConns=int32(n)}
 if v:=os.Getenv("DATABASE_MIN_CONNS");v!=""{n,e:=strconv.Atoi(v);if e!=nil||n<0||int32(n)>c.Database.MaxConns{return c,fmt.Errorf("invalid DATABASE_MIN_CONNS")};c.Database.MinConns=int32(n)}
 rawKey:=strings.TrimSpace(os.Getenv("STAFF_REFERRAL_HMAC_KEY"));if rawKey==""{return c,fmt.Errorf("STAFF_REFERRAL_HMAC_KEY is required for referral token storage")};decoded,e:=base64.StdEncoding.DecodeString(rawKey);if e!=nil{decoded,e=base64.RawStdEncoding.DecodeString(rawKey)};if e!=nil||len(decoded)!=32{return c,fmt.Errorf("STAFF_REFERRAL_HMAC_KEY must be base64-encoded 32 bytes")};c.ReferralHMACKey=decoded
 return c,nil
}
func envValueOrFile(envName,fileEnvName string)(string,error){
 path:=strings.TrimSpace(os.Getenv(fileEnvName))
 if path==""{return os.Getenv(envName),nil}
 raw,err:=os.ReadFile(path)
 if err!=nil{return "",fmt.Errorf("%s: cannot read secret file: %w",fileEnvName,err)}
 value:=strings.TrimSpace(string(raw))
 if value==""{return "",fmt.Errorf("%s points to an empty file",fileEnvName)}
 return value,nil
}
func env(k,d string)string{if v:=strings.TrimSpace(os.Getenv(k));v!=""{return v};return d}
