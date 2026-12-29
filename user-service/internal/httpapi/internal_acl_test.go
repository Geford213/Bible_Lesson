package httpapi

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func TestUserServiceInternalRouteScopes(t *testing.T) {
	tokens:=map[string]string{
		"lessons":"lessons-peer-secret-0123456789abcdef",
		"lessons_bot":"lessons-bot-peer-secret-0123456789",
		"notifications_bot":"notifications-peer-secret-0123456789",
	}
	handler:=servicehttp.RequireInternalServiceTokenRoutes(tokens,userServiceInternalRoutes(),http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){
		w.WriteHeader(http.StatusNoContent)
	}))
	tests:=[]struct{name,caller,method,path string;want int}{
		{name:"Lessons may validate curator assignment",caller:"lessons",method:http.MethodPost,path:"/internal/v1/users/curators/7/students/11/learning-access/validate",want:http.StatusNoContent},
		{name:"Lessons may resolve Telegram student identity",caller:"lessons",method:http.MethodGet,path:"/internal/v1/users/telegram/students/991122",want:http.StatusNoContent},
		{name:"notifications bot may resolve Telegram staff identity",caller:"notifications_bot",method:http.MethodGet,path:"/internal/v1/users/telegram/staff/7",want:http.StatusNoContent},
		{name:"Lessons cannot read staff notification preferences",caller:"lessons",method:http.MethodGet,path:"/internal/v1/users/staff/7/notifications/preferences",want:http.StatusForbidden},
		{name:"student bot may register students",caller:"lessons_bot",method:http.MethodPost,path:"/internal/v1/users/students/ensure",want:http.StatusNoContent},
		{name:"student bot cannot read staff notification feed",caller:"lessons_bot",method:http.MethodGet,path:"/internal/v1/users/staff/7/notifications",want:http.StatusForbidden},
		{name:"notifications bot may claim conversation outbox",caller:"notifications_bot",method:http.MethodPost,path:"/internal/v1/users/conversations/delivery-outbox/claim",want:http.StatusNoContent},
		{name:"notifications bot cannot register students",caller:"notifications_bot",method:http.MethodPost,path:"/internal/v1/users/students/ensure",want:http.StatusForbidden},
	}
	for _,tc:=range tests{
		t.Run(tc.name,func(t *testing.T){
			req:=httptest.NewRequest(tc.method,tc.path,nil)
			req.Header.Set(servicehttp.InternalServiceTokenHeader,tokens[tc.caller])
			rec:=httptest.NewRecorder()
			handler.ServeHTTP(rec,req)
			if rec.Code!=tc.want{t.Fatalf("status = %d, want %d",rec.Code,tc.want)}
		})
	}
}
