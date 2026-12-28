package repository

import (
 "context"
 "encoding/json"
 "errors"
 "fmt"
 "github.com/jackc/pgx/v5"
)

// ExportPersonalData reads only User Service-owned records. Learning records are
// gathered by the Lessons HTTP privacy contract in the application layer.
func(r *StudentRepository) ExportPersonalData(ctx context.Context,studentID int64)(json.RawMessage,error){
 if studentID<=0{return nil,ErrInvalidInput};ctx=withStudentRLS(ctx,studentID)
 const q=`
 SELECT jsonb_build_object(
  'format','bible-lesson-user-data','schema_version',1,'exported_at',statement_timestamp(),
  'profile',to_jsonb(s),
  'curator_assignments',COALESCE((SELECT jsonb_agg(to_jsonb(a) ORDER BY a.assigned_at,a.id) FROM "user".student_curator_assignments a WHERE a.student_id=s.id),'[]'::jsonb),
  'conversations',COALESCE((SELECT jsonb_agg(to_jsonb(c) ORDER BY c.created_at,c.id) FROM "user".conversations c WHERE c.student_id=s.id),'[]'::jsonb),
  'conversation_participants',COALESCE((SELECT jsonb_agg(to_jsonb(p) ORDER BY p.joined_at,p.id) FROM "user".conversation_participants p JOIN "user".conversations c ON c.id=p.conversation_id WHERE c.student_id=s.id),'[]'::jsonb),
  'conversation_messages',COALESCE((SELECT jsonb_agg(to_jsonb(m) ORDER BY m.created_at,m.id) FROM "user".conversation_messages m JOIN "user".conversations c ON c.id=m.conversation_id WHERE c.student_id=s.id),'[]'::jsonb),
  'conversation_message_reads',COALESCE((SELECT jsonb_agg(to_jsonb(r) ORDER BY r.read_at,r.message_id) FROM "user".conversation_message_reads r JOIN "user".conversations c ON c.id=r.conversation_id WHERE c.student_id=s.id),'[]'::jsonb),
  'conversation_message_deliveries',COALESCE((SELECT jsonb_agg(to_jsonb(d) ORDER BY d.created_at,d.id) FROM "user".conversation_message_deliveries d JOIN "user".conversation_messages m ON m.id=d.message_id JOIN "user".conversations c ON c.id=m.conversation_id WHERE c.student_id=s.id),'[]'::jsonb),
  'conversation_response_waits',COALESCE((SELECT jsonb_agg(to_jsonb(w) ORDER BY w.opened_at,w.id) FROM "user".conversation_response_waits w JOIN "user".conversations c ON c.id=w.conversation_id WHERE c.student_id=s.id),'[]'::jsonb),
  'chat_modes',COALESCE((SELECT jsonb_agg(to_jsonb(cm) ORDER BY cm.updated_at) FROM "user".student_chat_modes cm WHERE cm.student_id=s.id),'[]'::jsonb),
  'staff_event_notifications',COALESCE((SELECT jsonb_agg(to_jsonb(d) ORDER BY d.created_at,d.id) FROM "user".staff_event_notification_deliveries d WHERE d.student_id=s.id),'[]'::jsonb)
 ) FROM "user".students s WHERE s.id=$1
 `
 var payload []byte
 if err:=r.pool.QueryRow(ctx,q,studentID).Scan(&payload);err!=nil{if errors.Is(err,pgx.ErrNoRows){return nil,ErrNotFound};return nil,mapDatabaseError("export user-owned student data",err)}
 if !json.Valid(payload){return nil,fmt.Errorf("user data export returned invalid JSON")};return json.RawMessage(payload),nil
}

// DeletePersonalData atomically deletes only User Service-owned records. The
// caller must first use Lessons Service's privacy API to erase learning records.
func(r *StudentRepository) DeletePersonalData(ctx context.Context,studentID int64)error{
 if studentID<=0{return ErrInvalidInput};ctx=withStudentRLS(ctx,studentID)
 tx,err:=r.pool.Begin(ctx);if err!=nil{return mapDatabaseError("begin user data deletion",err)};defer func(){_=tx.Rollback(context.Background())}()
 var locked int64;if err:=tx.QueryRow(ctx,"SELECT id FROM "user".students WHERE id=$1 FOR UPDATE",studentID).Scan(&locked);err!=nil{if errors.Is(err,pgx.ErrNoRows){return ErrNotFound};return mapDatabaseError("lock student before erasure",err)}
 statements:=[]struct{name,sql string}{
  {"response waits",`DELETE FROM "user".conversation_response_waits w USING conversations c WHERE w.conversation_id=c.id AND c.student_id=$1`},
  {"conversation deliveries",`DELETE FROM "user".conversation_message_deliveries d USING conversation_messages m,conversations c WHERE d.message_id=m.id AND m.conversation_id=c.id AND c.student_id=$1`},
  {"conversation reads",`DELETE FROM "user".conversation_message_reads r USING conversations c WHERE r.conversation_id=c.id AND c.student_id=$1`},
  {"conversation messages",`DELETE FROM "user".conversation_messages m USING conversations c WHERE m.conversation_id=c.id AND c.student_id=$1`},
  {"conversation participants",`DELETE FROM "user".conversation_participants p USING conversations c WHERE p.conversation_id=c.id AND c.student_id=$1`},
  {"conversations",`DELETE FROM "user".conversations WHERE student_id=$1`},
  {"curator assignments",`DELETE FROM "user".student_curator_assignments WHERE student_id=$1`},
  {"chat modes",`DELETE FROM "user".student_chat_modes WHERE student_id=$1`},
  {"staff event notifications",`DELETE FROM "user".staff_event_notification_deliveries WHERE student_id=$1`},
  {"student audit",`DELETE FROM audit_events WHERE entity_type='student' AND entity_id=$1`},
 }
 for _,s:=range statements{if _,err:=tx.Exec(ctx,s.sql,studentID);err!=nil{return mapDatabaseError("delete student "+s.name,err)}}
 tag,err:=tx.Exec(ctx,"DELETE FROM "user".students WHERE id=$1",studentID);if err!=nil{return mapDatabaseError("delete student profile",err)};if tag.RowsAffected()!=1{return ErrNotFound}
 if err:=tx.Commit(ctx);err!=nil{return mapDatabaseError("commit user data deletion",err)};return nil
}
