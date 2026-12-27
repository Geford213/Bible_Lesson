package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Quantum103/Tele_arch/shared/pkg/servicehttp"
)

func TestLessonsInternalRouteScopes(t *testing.T) {
	tokens:=map[string]string{
		"user-service":"user-peer-secret-0123456789abcdef",
		"lessons_bot":"lessons-bot-peer-secret-0123456789",
		"importdocx":"importdocx-peer-secret-0123456789",
	}
	handler:=servicehttp.RequireInternalServiceTokenRoutes(tokens,lessonsInternalRoutes(),http.HandlerFunc(func(w http.ResponseWriter,_ *http.Request){
		w.WriteHeader(http.StatusNoContent)
	}))
	tests:=[]struct{name,caller,method,path string;want int}{
		{name:"User may resolve published lesson referral target",caller:"user-service",method:http.MethodGet,path:"/internal/v1/catalog/courses/3/lessons/4",want:http.StatusNoContent},
		{name:"User cannot import drafts",caller:"user-service",method:http.MethodPost,path:"/internal/v1/lessons/courses/3/authoring/import-draft",want:http.StatusForbidden},
		{name:"bot may start a course",caller:"lessons_bot",method:http.MethodPost,path:"/internal/v1/lessons-bot/courses/3/start",want:http.StatusNoContent},
		{name:"bot may submit a lesson answer",caller:"lessons_bot",method:http.MethodPost,path:"/internal/v1/lessons-bot/lesson-enrollments/4/answers",want:http.StatusNoContent},
		{name:"bot cannot invoke DOCX importer",caller:"lessons_bot",method:http.MethodPost,path:"/internal/v1/lessons/courses/3/authoring/import-draft",want:http.StatusForbidden},
		{name:"importer may create drafts",caller:"importdocx",method:http.MethodPost,path:"/internal/v1/lessons/courses/3/authoring/import-draft",want:http.StatusNoContent},
		{name:"importer cannot read catalog",caller:"importdocx",method:http.MethodGet,path:"/internal/v1/catalog/courses",want:http.StatusForbidden},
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
