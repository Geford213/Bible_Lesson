package service

import (
 "context"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
)

type StaffManagementStore interface {
 ListStaffAuditEvents(context.Context,int64,int,int64)(models.StaffAuditEventsPage,error)
 ListStaffAccounts(context.Context,int64)([]models.StaffAccountSummary,error)
 ListStudentsForStaff(context.Context,int64)([]models.AdminStudent,error)
 SetStudentLabel(context.Context,int64,int64,string)error
 AssignStudentCurator(context.Context,int64,int64,int64)error
 EndStudentCuratorAssignment(context.Context,int64,int64)error
 AssignStaffRole(context.Context,int64,int64,string)error
 RevokeStaffRole(context.Context,int64,int64,string)error
}
type StaffManagementService struct{store StaffManagementStore}
func NewStaffManagementService(store StaffManagementStore)*StaffManagementService{return &StaffManagementService{store:store}}
func(s *StaffManagementService)ListStudents(ctx context.Context,actorID int64)([]models.AdminStudent,error){if s==nil||s.store==nil||actorID<=0{return nil,models.ErrInvalidInput};return s.store.ListStudentsForStaff(ctx,actorID)}
func(s *StaffManagementService)SetStudentLabel(ctx context.Context,actorID,studentID int64,label string)error{if s==nil||s.store==nil{return models.ErrInvalidState};return s.store.SetStudentLabel(ctx,actorID,studentID,label)}
func(s *StaffManagementService)AssignStudentCurator(ctx context.Context,actorID,studentID,curatorID int64)error{if s==nil||s.store==nil{return models.ErrInvalidState};return s.store.AssignStudentCurator(ctx,actorID,studentID,curatorID)}
func(s *StaffManagementService)EndStudentCuratorAssignment(ctx context.Context,actorID,studentID int64)error{if s==nil||s.store==nil{return models.ErrInvalidState};return s.store.EndStudentCuratorAssignment(ctx,actorID,studentID)}
func(s *StaffManagementService)AssignStaffRole(ctx context.Context,actorID,targetID int64,role string)error{if s==nil||s.store==nil{return models.ErrInvalidState};return s.store.AssignStaffRole(ctx,actorID,targetID,role)}
func(s *StaffManagementService)RevokeStaffRole(ctx context.Context,actorID,targetID int64,role string)error{if s==nil||s.store==nil{return models.ErrInvalidState};return s.store.RevokeStaffRole(ctx,actorID,targetID,role)}

func(s *StaffManagementService)ListStaffAccounts(ctx context.Context,actorID int64)([]models.StaffAccountSummary,error){
 if s==nil||s.store==nil||actorID<=0{return nil,models.ErrInvalidInput}
 return s.store.ListStaffAccounts(ctx,actorID)
}

func(s *StaffManagementService)ListStaffAuditEvents(ctx context.Context,actorID int64,limit int,beforeID int64)(models.StaffAuditEventsPage,error){
 if s==nil||s.store==nil||actorID<=0{return models.StaffAuditEventsPage{},models.ErrInvalidInput}
 if limit==0{limit=50}
 return s.store.ListStaffAuditEvents(ctx,actorID,limit,beforeID)
}
