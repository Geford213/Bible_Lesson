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
 CreateLessonReferralCode(context.Context,int64,int64,int64,string)(models.StaffLessonReferralLink,error)
 GetLessonReferralTarget(context.Context,string)(models.StaffLessonReferralLink,error)
 AssignStudentByLessonReferral(context.Context,int64,string)(models.LessonReferralAssignmentResult,error)
}
type LessonReferralCatalog interface { GetPublishedLessonReferralTarget(context.Context,int64,int64)(models.StaffLessonReferralLink,error) }
type StaffReferralService struct{store StaffReferralStore;events ConversationEventPublisher;lessons LessonReferralCatalog}
func NewStaffReferralService(store StaffReferralStore,eventPublishers ...ConversationEventPublisher)*StaffReferralService{s:=&StaffReferralService{store:store};if len(eventPublishers)>0{s.events=eventPublishers[0]};return s}
func(s *StaffReferralService)SetLessonReferralCatalog(catalog LessonReferralCatalog){s.lessons=catalog}
func(s *StaffReferralService)GetReferralCode(ctx context.Context,staffID int64)(models.StaffReferralCode,error){if s==nil||s.store==nil||staffID<=0{return models.StaffReferralCode{},models.ErrInvalidInput};return s.store.GetReferralCode(ctx,staffID)}
func(s *StaffReferralService)GetOrCreateReferralCode(ctx context.Context,staffID int64)(models.StaffReferralCode,error){if s==nil||s.store==nil||staffID<=0{return models.StaffReferralCode{},models.ErrInvalidInput};a:=make([]byte,staffReferralCodeBytes);b:=make([]byte,staffReferralCodeBytes);if _,e:=rand.Read(a);e!=nil{return models.StaffReferralCode{},errors.New("could not generate referral code")};if _,e:=rand.Read(b);e!=nil{return models.StaffReferralCode{},errors.New("could not generate curator-only referral code")};return s.store.GetOrCreateReferralCode(ctx,staffID,staffReferralCodePrefix+hex.EncodeToString(a),staffReferralCuratorOnlyCodePrefix+hex.EncodeToString(b))}
func(s *StaffReferralService)AssignStudentByReferral(ctx context.Context,studentID int64,code string)(models.ReferralAssignmentResult,error){code=strings.TrimSpace(code);if s==nil||s.store==nil||studentID<=0||!validStaffReferralCode(code){return models.ReferralAssignmentResult{},models.ErrInvalidInput};result,e:=s.store.AssignStudentByReferral(ctx,studentID,code);if e==nil&&result.Assigned&&s.events!=nil{s.events.PublishConversationChanged()};return result,e}
func validStaffReferralCode(code string)bool{if len(code)==45&&strings.HasPrefix(code,"c_"){for _,v:=range code[2:]{if(v>='a'&&v<='z')||(v>='A'&&v<='Z')||(v>='0'&&v<='9')||v=='_'||v=='-'{continue};return false};return true};if len(code)!=64||(!strings.HasPrefix(code,"c_")&&!strings.HasPrefix(code,"k_")){return false};b,e:=hex.DecodeString(code[2:]);return e==nil&&len(b)==31&&hex.EncodeToString(b)==code[2:]}


const staffLessonReferralCodeBytes = 31

func validStaffLessonReferralCode(code string) bool {
	if len(code) != 64 || !strings.HasPrefix(code, "l_") {
		return false
	}
	raw, err := hex.DecodeString(code[2:])
	return err == nil && len(raw) == staffLessonReferralCodeBytes && hex.EncodeToString(raw) == code[2:]
}

func (s *StaffReferralService) CreateLessonReferralLink(ctx context.Context, staffID, courseID, lessonID int64) (models.StaffLessonReferralLink, error) {
	if s == nil || s.store == nil || staffID <= 0 || courseID <= 0 || lessonID <= 0 {
		return models.StaffLessonReferralLink{}, models.ErrInvalidInput
	}
	randomBytes := make([]byte, staffLessonReferralCodeBytes)
	if _, err := rand.Read(randomBytes); err != nil {
		return models.StaffLessonReferralLink{}, errors.New("could not generate lesson referral token")
	}
	if s.lessons == nil {
		return models.StaffLessonReferralLink{}, models.ErrServiceUnavailable
	}
	target, err := s.lessons.GetPublishedLessonReferralTarget(ctx, courseID, lessonID)
	if err != nil {
		return models.StaffLessonReferralLink{}, err
	}
	code := "l_" + hex.EncodeToString(randomBytes)
	link, err := s.store.CreateLessonReferralCode(ctx, staffID, courseID, lessonID, code)
	if err != nil {
		return models.StaffLessonReferralLink{}, err
	}
	link.CourseTitle, link.LessonTitle = target.CourseTitle, target.LessonTitle
	return link, nil
}

func (s *StaffReferralService) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (models.LessonReferralAssignmentResult, error) {
	code = strings.TrimSpace(code)
	if s == nil || s.store == nil || studentID <= 0 || !validStaffLessonReferralCode(code) {
		return models.LessonReferralAssignmentResult{}, models.ErrInvalidInput
	}
	if s.lessons == nil {
		return models.LessonReferralAssignmentResult{}, models.ErrServiceUnavailable
	}
	target, err := s.store.GetLessonReferralTarget(ctx, code)
	if err != nil {
		return models.LessonReferralAssignmentResult{}, err
	}
	published, err := s.lessons.GetPublishedLessonReferralTarget(ctx, target.CourseID, target.LessonID)
	if err != nil {
		return models.LessonReferralAssignmentResult{}, err
	}
	result, err := s.store.AssignStudentByLessonReferral(ctx, studentID, code)
	if err != nil {
		return models.LessonReferralAssignmentResult{}, err
	}
	result.CourseTitle, result.LessonTitle = published.CourseTitle, published.LessonTitle
	if result.Assigned && s.events != nil {
		s.events.PublishConversationChanged()
	}
	return result, nil
}
