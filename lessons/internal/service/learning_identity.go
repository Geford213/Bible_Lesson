package service

import (
 "context"
 "github.com/Quantum103/Tele_arch/lessons/internal/domain"
)

func(s *LearningService)requireActiveStudent(ctx context.Context,studentID int64)error{
 if studentID<=0{return domain.ErrInvalidInput}
 student,err:=s.students.GetByID(ctx,studentID);if err!=nil{return err}
 if student.AccountStatus!="active"{return domain.ErrInvalidState}
 return nil
}
