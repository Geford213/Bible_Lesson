package service

import (
 "context"
 "crypto/rand"
 "encoding/hex"
 "errors"
 "strings"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

const(staffReferralCodePrefix="c_";staffReferralCuratorOnlyCodePrefix="k_";staffReferralCodeBytes=31)
type StaffReferralStore interface{
 GetReferralCode(context.Context,int64)(models.StaffReferralCode,error)
 GetOrCreateReferralCode(context.Context,int64,string,string)(models.StaffReferralCode,error)
 AssignStudentByReferral(context.Context,int64,string)(models.ReferralAssignmentResult,error)
}
type StaffReferralService struct{store StaffReferralStore;events ConversationEventPublisher}
func NewStaffReferralService(store StaffReferralStore,eventPublishers ...ConversationEventPublisher)*StaffReferralService{s:=&StaffReferralService{store:store};if len(eventPublishers)>0{s.events=eventPublishers[0]};return s}
func(s *StaffReferralService)GetReferralCode(ctx context.Context,staffID int64)(models.StaffReferralCode,error){if s==nil||s.store==nil||staffID<=0{return models.StaffReferralCode{},models.ErrInvalidInput};return s.store.GetReferralCode(ctx,staffID)}
func(s *StaffReferralService)GetOrCreateReferralCode(ctx context.Context,staffID int64)(models.StaffReferralCode,error){if s==nil||s.store==nil||staffID<=0{return models.StaffReferralCode{},models.ErrInvalidInput};a:=make([]byte,staffReferralCodeBytes);b:=make([]byte,staffReferralCodeBytes);if _,e:=rand.Read(a);e!=nil{return models.StaffReferralCode{},errors.New("could not generate referral code")};if _,e:=rand.Read(b);e!=nil{return models.StaffReferralCode{},errors.New("could not generate curator-only referral code")};return s.store.GetOrCreateReferralCode(ctx,staffID,staffReferralCodePrefix+hex.EncodeToString(a),staffReferralCuratorOnlyCodePrefix+hex.EncodeToString(b))}
func(s *StaffReferralService)AssignStudentByReferral(ctx context.Context,studentID int64,code string)(models.ReferralAssignmentResult,error){code=strings.TrimSpace(code);if s==nil||s.store==nil||studentID<=0||!validStaffReferralCode(code){return models.ReferralAssignmentResult{},models.ErrInvalidInput};result,e:=s.store.AssignStudentByReferral(ctx,studentID,code);if e==nil&&result.Assigned&&s.events!=nil{s.events.PublishConversationChanged()};return result,e}
func validStaffReferralCode(code string)bool{if len(code)==45&&strings.HasPrefix(code,"c_"){for _,v:=range code[2:]{if(v>='a'&&v<='z')||(v>='A'&&v<='Z')||(v>='0'&&v<='9')||v=='_'||v=='-'{continue};return false};return true};if len(code)!=64||(!strings.HasPrefix(code,"c_")&&!strings.HasPrefix(code,"k_")){return false};b,e:=hex.DecodeString(code[2:]);return e==nil&&len(b)==31&&hex.EncodeToString(b)==code[2:]}
