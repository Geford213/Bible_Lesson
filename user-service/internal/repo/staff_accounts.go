package repository

import (
 "context"
 "fmt"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/jackc/pgx/v5/pgxpool"
)
type StaffManagementRepository struct{pool *pgxpool.Pool;referralHMACKey []byte}
func NewStaffManagementRepository(pool *pgxpool.Pool)*StaffManagementRepository{return &StaffManagementRepository{pool:pool}}
func NewStaffManagementRepositoryWithReferralHMACKey(pool *pgxpool.Pool,key []byte)(*StaffManagementRepository,error){
 if pool==nil{return nil,fmt.Errorf("staff management PostgreSQL pool is required")}
 if len(key)!=32{return nil,fmt.Errorf("staff referral HMAC key must contain 32 bytes")}
 return &StaffManagementRepository{pool:pool,referralHMACKey:append([]byte(nil),key...)},nil
}
func(r *StaffManagementRepository)ListStaffAccounts(ctx context.Context,actorID int64)([]models.StaffAccountSummary,error){
 if r==nil||r.pool==nil||actorID<=0{return nil,ErrInvalidInput}
 if err:=requireActiveRole(ctx,r.pool,actorID,"administrator");err!=nil{return nil,err}
 rows,err:=r.pool.Query(ctx,`SELECT account.id,account.display_name,COALESCE(account.email,''),account.account_status,
 account.must_change_password,account.created_at,account.mfa_enabled,account.mfa_last_reset_at,
 reset_by.display_name,
 ARRAY(SELECT role.role_code FROM staff_role_assignments assignment JOIN staff_roles role ON role.id=assignment.role_id
 WHERE assignment.staff_id=account.id AND assignment.revoked_at IS NULL ORDER BY role.role_code)
 FROM staff_accounts account
 LEFT JOIN staff_accounts reset_by ON reset_by.id=account.mfa_last_reset_by_staff_id
 ORDER BY account.created_at DESC,account.id DESC`)
 if err!=nil{return nil,mapDatabaseError("list staff profiles",err)};defer rows.Close()
 result:=make([]models.StaffAccountSummary,0)
 for rows.Next(){var v models.StaffAccountSummary;if err:=rows.Scan(&v.ID,&v.DisplayName,&v.Email,&v.AccountStatus,&v.MustChangePassword,&v.CreatedAt,&v.MFAEnabled,&v.MFALastResetAt,&v.MFALastResetByDisplayName,&v.Roles);err!=nil{return nil,mapDatabaseError("scan staff profile",err)};if v.Roles==nil{v.Roles=[]string{}};result=append(result,v)}
 if err:=rows.Err();err!=nil{return nil,mapDatabaseError("iterate staff profiles",err)};return result,nil
}
