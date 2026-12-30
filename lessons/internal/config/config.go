package config

import (
 "errors"
 "fmt"
 "net/url"
 "os"
	"regexp"
 "strings"

 "github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
 DatabaseURL string
 SystemDatabaseURL string
 RLSContextKey []byte
 RLSContextKeyID string
 AuthServiceURL string
 UserServiceURL string
 NotificationsServiceURL string
 InternalServiceTokens map[string]string
 AuthServiceToken string
 UserServiceToken string
 InternalServiceToken string // deprecated; not used for internal authentication
 PublicOrigin string
 HTTPAddr string
}
func Load()(Config,error){
 databaseURL, err := envValueOrFile("LESSONS_DATABASE_URL","LESSONS_DATABASE_URL_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons runtime database credentials: %w",err) }
 systemDatabaseURL, err := envValueOrFile("LESSONS_SYSTEM_DATABASE_URL","LESSONS_SYSTEM_DATABASE_URL_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons system database credentials: %w",err) }
 tokenUserService, err := envValueOrFile("LESSONS_TOKEN_USER_SERVICE","LESSONS_TOKEN_USER_SERVICE_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for User Service: %w",err) }
 tokenLessonsBot, err := envValueOrFile("LESSONS_TOKEN_LESSONS_BOT","LESSONS_TOKEN_LESSONS_BOT_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for Lessons Bot: %w",err) }
 tokenImportDOCX, err := envValueOrFile("LESSONS_TOKEN_IMPORTDOCX","LESSONS_TOKEN_IMPORTDOCX_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for importDOCX: %w",err) }
 authServiceToken, err := envValueOrFile("AUTH_SERVICE_TOKEN","AUTH_SERVICE_TOKEN_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Auth Service peer credential: %w",err) }
 userServiceToken, err := envValueOrFile("USER_SERVICE_TOKEN","USER_SERVICE_TOKEN_FILE")
 if err != nil { return Config{}, fmt.Errorf("load User Service peer credential: %w",err) }
 contextKeyPath:=getenv("PLATFORM_CONTEXT_HMAC_KEY_FILE")
 contextKey,err:=rlscontext.LoadKeyFile(contextKeyPath)
 if err!=nil{return Config{},fmt.Errorf("load Platform RLS signing key: %w",err)}
 contextKeyID,err:=envValueOrFile("PLATFORM_CONTEXT_KEY_ID","PLATFORM_CONTEXT_KEY_ID_FILE")
 if err!=nil{return Config{},fmt.Errorf("load Platform RLS signing key ID: %w",err)}
 if !regexp.MustCompile(`^[0-9a-f]{16}package config

import (
 "errors"
 "fmt"
 "net/url"
 "os"
	"regexp"
 "strings"

 "github.com/Quantum103/Tele_arch/shared/pkg/rlscontext"
	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

type Config struct {
 DatabaseURL string
 SystemDatabaseURL string
 RLSContextKey []byte
 RLSContextKeyID string
 AuthServiceURL string
 UserServiceURL string
 NotificationsServiceURL string
 InternalServiceTokens map[string]string
 AuthServiceToken string
 UserServiceToken string
 InternalServiceToken string // deprecated; not used for internal authentication
 PublicOrigin string
 HTTPAddr string
}
func Load()(Config,error){
 databaseURL, err := envValueOrFile("LESSONS_DATABASE_URL","LESSONS_DATABASE_URL_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons runtime database credentials: %w",err) }
 systemDatabaseURL, err := envValueOrFile("LESSONS_SYSTEM_DATABASE_URL","LESSONS_SYSTEM_DATABASE_URL_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons system database credentials: %w",err) }
 tokenUserService, err := envValueOrFile("LESSONS_TOKEN_USER_SERVICE","LESSONS_TOKEN_USER_SERVICE_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for User Service: %w",err) }
 tokenLessonsBot, err := envValueOrFile("LESSONS_TOKEN_LESSONS_BOT","LESSONS_TOKEN_LESSONS_BOT_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for Lessons Bot: %w",err) }
 tokenImportDOCX, err := envValueOrFile("LESSONS_TOKEN_IMPORTDOCX","LESSONS_TOKEN_IMPORTDOCX_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Lessons peer credential for importDOCX: %w",err) }
 authServiceToken, err := envValueOrFile("AUTH_SERVICE_TOKEN","AUTH_SERVICE_TOKEN_FILE")
 if err != nil { return Config{}, fmt.Errorf("load Auth Service peer credential: %w",err) }
).MatchString(strings.TrimSpace(contextKeyID)){
  return Config{},errors.New("PLATFORM_CONTEXT_KEY_ID must contain 16 lowercase hexadecimal characters")
 }
 c:=Config{
  DatabaseURL:databaseURL,
  SystemDatabaseURL:systemDatabaseURL,
  RLSContextKey:contextKey,
  RLSContextKeyID:strings.TrimSpace(contextKeyID),
  AuthServiceURL:getenv("AUTH_SERVICE_URL"),
  UserServiceURL:getenv("USER_SERVICE_URL"),
  NotificationsServiceURL:getenv("NOTIFICATIONS_SERVICE_URL"),
  InternalServiceTokens:map[string]string{
   "user-service":strings.TrimSpace(tokenUserService),
   "lessons_bot":strings.TrimSpace(tokenLessonsBot),
   "importdocx":strings.TrimSpace(tokenImportDOCX),
  },
  AuthServiceToken:strings.TrimSpace(authServiceToken),
  UserServiceToken:strings.TrimSpace(userServiceToken),
  PublicOrigin:getenv("LESSONS_PUBLIC_ORIGIN"),
  HTTPAddr:getenv("LESSONS_HTTP_ADDR"),
 }
 if c.HTTPAddr==""{c.HTTPAddr=":8083"}
 required:=[]struct{name,value string}{
  {"LESSONS_DATABASE_URL",c.DatabaseURL},
  {"AUTH_SERVICE_URL",c.AuthServiceURL},{"USER_SERVICE_URL",c.UserServiceURL},
  {"NOTIFICATIONS_SERVICE_URL",c.NotificationsServiceURL},
 }
 for _,item:=range required{if item.value==""{return Config{},errors.New(item.name+" is required")}}
 if err:=servicehttp.ValidateInternalServiceTokens(c.InternalServiceTokens);err!=nil{return Config{},fmt.Errorf("Lessons inbound peer credentials: %w",err)}
 allPeerTokens:=map[string]string{
  "inbound:user-service":c.InternalServiceTokens["user-service"],
  "inbound:lessons_bot":c.InternalServiceTokens["lessons_bot"],
  "inbound:importdocx":c.InternalServiceTokens["importdocx"],
  "outbound:auth-service":c.AuthServiceToken,
  "outbound:user-service":c.UserServiceToken,
 }
 if err:=servicehttp.ValidateInternalServiceTokens(allPeerTokens);err!=nil{return Config{},fmt.Errorf("Lessons peer credentials must all be strong and unique: %w",err)}
 origin,err:=url.Parse(c.PublicOrigin)
 if err!=nil||origin==nil||(origin.Scheme!="https"&&origin.Scheme!="http")||origin.Host==""||origin.User!=nil||origin.Path!=""||origin.RawQuery!=""||origin.Fragment!=""{
  return Config{},errors.New("LESSONS_PUBLIC_ORIGIN must be an absolute http(s) origin")
 }
 return c,nil
}
func envValueOrFile(envName,fileEnvName string)(string,error){
 path:=strings.TrimSpace(os.Getenv(fileEnvName))
 if path==""{return getenv(envName),nil}
 raw,err:=os.ReadFile(path)
 if err!=nil{return "",fmt.Errorf("%s: cannot read secret file: %w",fileEnvName,err)}
 value:=strings.TrimSpace(string(raw))
 if value==""{return "",fmt.Errorf("%s points to an empty file",fileEnvName)}
 return value,nil
}
func getenv(key string)string{return strings.TrimSpace(os.Getenv(key))}
