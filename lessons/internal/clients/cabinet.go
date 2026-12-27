package clients
import("context";"net/http";"strconv";"time")
type StudentCabinetMetadata struct {
 RegisteredAt time.Time `json:"registered_at"`
 UnreadConversationMessages int `json:"unread_conversation_messages"`
}
func(c *UserClient)GetStudentCabinetMetadata(ctx context.Context,studentID int64)(StudentCabinetMetadata,error){
 var out StudentCabinetMetadata
 err:=c.request(ctx,http.MethodGet,"/internal/v1/users/students/"+strconv.FormatInt(studentID,10)+"/cabinet-metadata",nil,&out)
 return out,err
}
