package service

import(
 "context"
 "github.com/Quantum103/Tele_arch/lessons/internal/clients"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

type StudentCabinetMetadataProvider interface {
 GetStudentCabinetMetadata(context.Context,int64)(clients.StudentCabinetMetadata,error)
}
type StudentCabinetLearningStore interface {
 GetStudentCabinetCourses(context.Context,int64)([]domain.StudentCabinetCourse,int,int,error)
}
type StudentCabinetService struct{users StudentCabinetMetadataProvider; learning StudentCabinetLearningStore}
func NewStudentCabinetService(users StudentCabinetMetadataProvider,learning StudentCabinetLearningStore)*StudentCabinetService{
 return &StudentCabinetService{users:users,learning:learning}
}
func(s *StudentCabinetService)GetStudentCabinet(ctx context.Context,studentID int64)(domain.StudentCabinet,error){
 if studentID<=0{return domain.StudentCabinet{},domain.ErrInvalidInput}
 metadata,err:=s.users.GetStudentCabinetMetadata(ctx,studentID);if err!=nil{return domain.StudentCabinet{},err}
 courses,completedCourses,completedLessons,err:=s.learning.GetStudentCabinetCourses(ctx,studentID);if err!=nil{return domain.StudentCabinet{},err}
 if courses==nil{courses=[]domain.StudentCabinetCourse{}}
 return domain.StudentCabinet{RegisteredAt:metadata.RegisteredAt,CompletedCourses:completedCourses,CompletedLessons:completedLessons,UnreadConversationMessages:metadata.UnreadConversationMessages,Courses:courses},nil
}
