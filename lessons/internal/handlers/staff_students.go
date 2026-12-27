package handlers

import (
 "net/http"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
)

func(h *handlers)staffCuratorStudents(w http.ResponseWriter,r *http.Request){
 identity:=staffIdentityFromRequest(r)
 items,err:=h.users.ListAssignedStudents(r.Context(),identity.StaffID)
 if err!=nil{h.writeAPIError(w,err,"получить учеников куратора");return}
 if items==nil{items=[]clients.AssignedStudent{}}
 writeJSON(w,http.StatusOK,map[string]any{"students":items})
}
