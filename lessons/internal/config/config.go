package config

import (
 "errors"
 "net/url"
 "os"
 "strings"
)

type Config struct {
 DatabaseURL string
 SystemDatabaseURL string
 AuthServiceURL string
 UserServiceURL string
 NotificationsServiceURL string
 InternalServiceToken string
 PublicOrigin string
 HTTPAddr string
}
func Load()(Config,error){
 c:=Config{
  DatabaseURL:getenv("LESSONS_DATABASE_URL"),
  SystemDatabaseURL:getenv("LESSONS_SYSTEM_DATABASE_URL"),
  AuthServiceURL:getenv("AUTH_SERVICE_URL"),
  UserServiceURL:getenv("USER_SERVICE_URL"),
  NotificationsServiceURL:getenv("NOTIFICATIONS_SERVICE_URL"),
  InternalServiceToken:getenv("INTERNAL_SERVICE_TOKEN"),
  PublicOrigin:getenv("LESSONS_PUBLIC_ORIGIN"),
  HTTPAddr:getenv("LESSONS_HTTP_ADDR"),
 }
 if c.HTTPAddr==""{c.HTTPAddr=":8083"}
 required:=[]struct{name,value string}{
  {"LESSONS_DATABASE_URL",c.DatabaseURL},{"LESSONS_SYSTEM_DATABASE_URL",c.SystemDatabaseURL},
  {"AUTH_SERVICE_URL",c.AuthServiceURL},{"USER_SERVICE_URL",c.UserServiceURL},
  {"NOTIFICATIONS_SERVICE_URL",c.NotificationsServiceURL},{"INTERNAL_SERVICE_TOKEN",c.InternalServiceToken},
 }
 for _,item:=range required{if item.value==""{return Config{},errors.New(item.name+" is required")}}
 origin,err:=url.Parse(c.PublicOrigin)
 if err!=nil||origin==nil||(origin.Scheme!="https"&&origin.Scheme!="http")||origin.Host==""||origin.User!=nil||origin.Path!=""||origin.RawQuery!=""||origin.Fragment!=""{
  return Config{},errors.New("LESSONS_PUBLIC_ORIGIN must be an absolute http(s) origin")
 }
 return c,nil
}
func getenv(key string)string{return strings.TrimSpace(os.Getenv(key))}
