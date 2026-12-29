package repository

import (
 "context"
 "crypto/hmac"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "fmt"
 "strings"
 models "github.com/Quantum103/Tele_arch/user-service/internal/models"
 "github.com/jackc/pgx/v5"
 "github.com/jackc/pgx/v5/pgtype"
)
const(staffReferralCodePrefix="c_";staffReferralCuratorOnlyCodePrefix="k_";staffReferralLegacyCodeBytes=43)
func validLegacyStaffReferralCode(code string)bool{if len(code)!=45||!strings.HasPrefix(code,"c_"){return false};for _,x:=range code[2:]{if(x>='a'&&x<='z')||(x>='A'&&x<='Z')||(x>='0'&&x<='9')||x=='_'||x=='-'{continue};return false};return true}
func validStaffReferralCode(code string)bool{if validLegacyStaffReferralCode(code){return true};if len(code)!=64||(!strings.HasPrefix(code,"c_")&&!strings.HasPrefix(code,"k_")){return false};b,e:=hex.DecodeString(code[2:]);return e==nil&&len(b)==31&&hex.EncodeToString(b)==code[2:]}
func staffReferralLegacyCodeHMAC(key []byte,code string)[]byte{m:=hmac.New(sha256.New,key);_,_=m.Write([]byte(code));return m.Sum(nil)}
func(r *StaffManagementRepository)BackfillLegacyReferralCodes(ctx context.Context)error{if r==nil||r.pool==nil||len(r.referralHMACKey)!=32{return ErrInvalidState};tx,e:=r.pool.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return mapDatabaseError("begin referral HMAC backfill",e)};defer func(){_=tx.Rollback(ctx)}()
 rows,e:=tx.Query(ctx,`SELECT staff_id,legacy_code FROM "user".staff_referral_codes WHERE legacy_code IS NOT NULL ORDER BY staff_id FOR UPDATE`);if e!=nil{return mapDatabaseError("read legacy referral codes",e)}
 type item struct{id int64;code string};all:=make([]item,0);for rows.Next(){var x item;if e:=rows.Scan(&x.id,&x.code);e!=nil{rows.Close();return mapDatabaseError("scan legacy referral code",e)};all=append(all,x)};if e:=rows.Err();e!=nil{rows.Close();return mapDatabaseError("iterate legacy referral codes",e)};rows.Close()
 for _,x:=range all{if !validLegacyStaffReferralCode(x.code){return fmt.Errorf("legacy referral code for staff_id %d has invalid format",x.id)};tag,e:=tx.Exec(ctx,`UPDATE "user".staff_referral_codes SET legacy_code_hmac=$2,legacy_code=NULL WHERE staff_id=$1 AND legacy_code=$3 AND legacy_code_hmac IS NULL`,x.id,staffReferralLegacyCodeHMAC(r.referralHMACKey,x.code),x.code);if e!=nil{return mapDatabaseError("store legacy referral HMAC",e)};if tag.RowsAffected()!=1{return fmt.Errorf("legacy referral code for staff_id %d changed during migration",x.id)}}
 if e:=tx.Commit(ctx);e!=nil{return mapDatabaseError("commit referral HMAC backfill",e)};return nil}
func requireActiveRole(ctx context.Context, q interface{ QueryRow(context.Context, string, ...any) pgx.Row }, staffID int64, roles ...string) error {
	if staffID <= 0 || len(roles) == 0 {
		return ErrInvalidInput
	}
	actorID, revision, hasActor := ActorRLSIdentity(ctx)
	var expectedRevision any
	if hasActor {
		if actorID != staffID {
			return ErrUnauthorized
		}
		expectedRevision = revision
	}
	var allowed bool
	err := q.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1
			FROM "user".staff_profiles profile
			JOIN "user".staff_authorization_projection authorization
			  ON authorization.staff_id = profile.staff_id
			WHERE profile.staff_id = $1
			  AND profile.business_status = 'active'
			  AND authorization.auth_status = 'active'
			  AND ($2::bigint IS NULL OR authorization.authorization_revision = $2)
			  AND authorization.role_codes && $3::text[]
		)
	`, staffID, expectedRevision, roles).Scan(&allowed)
	if err != nil {
		return mapDatabaseError("recheck Auth staff authorization projection", err)
	}
	if !allowed {
		return ErrUnauthorized
	}
	return nil
}

func(r *StaffManagementRepository)GetReferralCode(ctx context.Context,staffID int64)(models.StaffReferralCode,error){if r==nil||r.pool==nil||staffID<=0{return models.StaffReferralCode{},ErrInvalidInput};if e:=requireActiveRole(ctx,r.pool,staffID,"curator","administrator");e!=nil{return models.StaffReferralCode{},e};var v models.StaffReferralCode;e:=r.pool.QueryRow(ctx,`SELECT staff_id,code,curator_only_code,created_at FROM "user".staff_referral_codes WHERE staff_id=$1`,staffID).Scan(&v.StaffID,&v.Code,&v.CuratorOnlyCode,&v.CreatedAt);if errors.Is(e,pgx.ErrNoRows){return models.StaffReferralCode{},ErrNotFound};if e!=nil{return models.StaffReferralCode{},mapDatabaseError("read staff referral code",e)};return v,nil}
func(r *StaffManagementRepository)GetOrCreateReferralCode(ctx context.Context,staffID int64,code,curatorCode string)(models.StaffReferralCode,error){if r==nil||r.pool==nil||staffID<=0||!validStaffReferralCode(code)||!validStaffReferralCode(curatorCode)||!strings.HasPrefix(code,"c_")||!strings.HasPrefix(curatorCode,"k_"){return models.StaffReferralCode{},ErrInvalidInput};tx,e:=r.pool.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return models.StaffReferralCode{},mapDatabaseError("begin referral create",e)};defer func(){_=tx.Rollback(ctx)}();var active bool;if e=tx.QueryRow(ctx,"SELECT account_status='active' FROM \"user\".staff_accounts WHERE id=$1 FOR UPDATE",staffID).Scan(&active);e!=nil{if errors.Is(e,pgx.ErrNoRows){return models.StaffReferralCode{},ErrNotFound};return models.StaffReferralCode{},mapDatabaseError("lock staff referral owner",e)};if !active{return models.StaffReferralCode{},ErrInvalidState};if e:=requireActiveRole(ctx,tx,staffID,"curator","administrator");e!=nil{return models.StaffReferralCode{},e};var v models.StaffReferralCode;e=tx.QueryRow(ctx,`SELECT staff_id,code,curator_only_code,created_at FROM "user".staff_referral_codes WHERE staff_id=$1 FOR UPDATE`,staffID).Scan(&v.StaffID,&v.Code,&v.CuratorOnlyCode,&v.CreatedAt);if e==nil{if e=tx.Commit(ctx);e!=nil{return models.StaffReferralCode{},mapDatabaseError("commit referral lookup",e)};return v,nil};if !errors.Is(e,pgx.ErrNoRows){return models.StaffReferralCode{},mapDatabaseError("read existing referral",e)};e=tx.QueryRow(ctx,`INSERT INTO "user".staff_referral_codes(staff_id,code,curator_only_code) VALUES($1,$2,$3) RETURNING staff_id,code,curator_only_code,created_at`,staffID,code,curatorCode).Scan(&v.StaffID,&v.Code,&v.CuratorOnlyCode,&v.CreatedAt);if e!=nil{return models.StaffReferralCode{},mapDatabaseError("create referral code",e)};if e=tx.Commit(ctx);e!=nil{return models.StaffReferralCode{},mapDatabaseError("commit referral code",e)};return v,nil}
func(r *StaffManagementRepository)AssignStudentByReferral(ctx context.Context,studentID int64,code string)(models.ReferralAssignmentResult,error){if r==nil||r.pool==nil||studentID<=0||!validStaffReferralCode(code){return models.ReferralAssignmentResult{},ErrInvalidInput};ctx=withSystemAccess(ctx);tx,e:=r.pool.BeginTx(ctx,pgx.TxOptions{});if e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("begin referral redemption",e)};defer func(){_=tx.Rollback(ctx)}();var state string;e=tx.QueryRow(ctx,`SELECT account_status FROM "user".students WHERE id=$1 FOR UPDATE`,studentID).Scan(&state);if errors.Is(e,pgx.ErrNoRows){return models.ReferralAssignmentResult{},ErrNotFound};if e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("lock referred student",e)};if state!="active"{return models.ReferralAssignmentResult{},ErrInvalidState};var digest []byte;if validLegacyStaffReferralCode(code){if len(r.referralHMACKey)!=32{return models.ReferralAssignmentResult{},ErrInvalidState};digest=staffReferralLegacyCodeHMAC(r.referralHMACKey,code)};var curator int64;var policy string;e=tx.QueryRow(ctx,`SELECT f.staff_id,CASE WHEN f.curator_only_code=$1 THEN 'curator_only' ELSE 'choice' END FROM "user".staff_referral_codes f WHERE (f.code=$1 OR f.curator_only_code=$1 OR f.legacy_code_hmac=$2) AND EXISTS(SELECT 1 FROM "user".staff_accounts sa JOIN "user".staff_role_assignments a ON a.staff_id=sa.id AND a.revoked_at IS NULL JOIN "user".staff_roles ro ON ro.id=a.role_id WHERE sa.id=f.staff_id AND sa.account_status='active' AND ro.role_code IN ('curator','administrator')) FOR UPDATE OF f`,code,digest).Scan(&curator,&policy);if errors.Is(e,pgx.ErrNoRows){return models.ReferralAssignmentResult{},ErrNotFound};if e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("resolve referral code",e)};var previous int64;var previousStatus string;e=tx.QueryRow(ctx,`SELECT curator_staff_id,status FROM "user".student_curator_assignments WHERE student_id=$1 ORDER BY assigned_at DESC,id DESC LIMIT 1 FOR UPDATE`,studentID).Scan(&previous,&previousStatus);if e==nil{if previousStatus=="active"&&previous==curator{if _,e=tx.Exec(ctx,`UPDATE "user".students SET course_mode_policy=$2 WHERE id=$1`,studentID,policy);e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("set referral course mode",e)};if e=tx.Commit(ctx);e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("commit existing referral assignment",e)};return models.ReferralAssignmentResult{CuratorStaffID:curator,AlreadyAssigned:true,CourseModePolicy:policy},nil};return models.ReferralAssignmentResult{},ErrConflict};if !errors.Is(e,pgx.ErrNoRows){return models.ReferralAssignmentResult{},mapDatabaseError("read prior curator assignment",e)};if e:=assignStudentCuratorTx(ctx,tx,studentID,curator,nil,pgtype.Int8{},"student.curator.referral_assign");e!=nil{return models.ReferralAssignmentResult{},e};if _,e=tx.Exec(ctx,`UPDATE "user".students SET course_mode_policy=$2 WHERE id=$1`,studentID,policy);e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("set referral course mode",e)};if e=tx.Commit(ctx);e!=nil{return models.ReferralAssignmentResult{},mapDatabaseError("commit referral assignment",e)};return models.ReferralAssignmentResult{CuratorStaffID:curator,Assigned:true,CourseModePolicy:policy},nil}


func validStaffLessonReferralCode(code string) bool {
	if len(code) != 64 || !strings.HasPrefix(code, "l_") {
		return false
	}
	raw, err := hex.DecodeString(code[2:])
	return err == nil && len(raw) == 31 && hex.EncodeToString(raw) == code[2:]
}

// CreateLessonReferralCode stores only an HMAC digest for a staff-owned invitation.
func (r *StaffManagementRepository) CreateLessonReferralCode(ctx context.Context, staffID, courseID, lessonID int64, code string) (models.StaffLessonReferralLink, error) {
	if r == nil || r.pool == nil || staffID <= 0 || courseID <= 0 || lessonID <= 0 || !validStaffLessonReferralCode(code) {
		return models.StaffLessonReferralLink{}, ErrInvalidInput
	}
	if len(r.referralHMACKey) != 32 {
		return models.StaffLessonReferralLink{}, ErrInvalidState
	}
	digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, code)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.StaffLessonReferralLink{}, mapDatabaseError("begin lesson referral creation", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var staffAllowed bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM "user".staff_accounts staff
			WHERE staff.id = $1 AND staff.account_status = 'active'
			  AND EXISTS (
				  SELECT 1 FROM "user".staff_role_assignments assignment
				  JOIN "user".staff_roles role ON role.id = assignment.role_id
				  WHERE assignment.staff_id = staff.id
				    AND assignment.revoked_at IS NULL
				    AND role.role_code IN ('curator', 'administrator')
			  )
		)
	`, staffID).Scan(&staffAllowed); err != nil {
		return models.StaffLessonReferralLink{}, mapDatabaseError("verify lesson referral owner", err)
	}
	if !staffAllowed {
		return models.StaffLessonReferralLink{}, ErrInvalidState
	}
	link := models.StaffLessonReferralLink{Code: code, CourseID: courseID, LessonID: lessonID}
	err = tx.QueryRow(ctx, `
		INSERT INTO "user".staff_lesson_referral_codes(staff_id, course_id, lesson_id, code_hmac)
		VALUES($1, $2, $3, $4)
		RETURNING created_at
	`, staffID, courseID, lessonID, digest).Scan(&link.CreatedAt)
	if err != nil {
		return models.StaffLessonReferralLink{}, mapDatabaseError("store lesson referral HMAC", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return models.StaffLessonReferralLink{}, mapDatabaseError("commit lesson referral", err)
	}
	return link, nil
}

// GetLessonReferralTarget resolves the invitation metadata from User Service's
// own table. Course/lesson existence and publication are checked by Lessons over HTTP.
func (r *StaffManagementRepository) GetLessonReferralTarget(ctx context.Context, code string) (models.StaffLessonReferralLink, error) {
	ctx = withSystemAccess(ctx)
	if r == nil || r.pool == nil || !validStaffLessonReferralCode(code) || len(r.referralHMACKey) != 32 {
		return models.StaffLessonReferralLink{}, ErrInvalidInput
	}
	digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, code)
	var target models.StaffLessonReferralLink
	err := r.pool.QueryRow(ctx, `
		SELECT referral.course_id, referral.lesson_id
		FROM "user".staff_lesson_referral_codes referral
		JOIN "user".staff_accounts staff ON staff.id = referral.staff_id
		WHERE referral.code_hmac = $1
		  AND staff.account_status = 'active'
		  AND EXISTS (
			  SELECT 1
			  FROM "user".staff_role_assignments assignment
			  JOIN "user".staff_roles role ON role.id = assignment.role_id
			  WHERE assignment.staff_id = staff.id
			    AND assignment.revoked_at IS NULL
			    AND role.role_code IN ('curator', 'administrator')
		  )
	`, digest).Scan(&target.CourseID, &target.LessonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.StaffLessonReferralLink{}, ErrNotFound
	}
	if err != nil {
		return models.StaffLessonReferralLink{}, mapDatabaseError("resolve lesson referral target", err)
	}
	return target, nil
}

// AssignStudentByLessonReferral only accesses User Service-owned tables.
// Lessons Service separately confirms publication and enforces enrollment rules.
func (r *StaffManagementRepository) AssignStudentByLessonReferral(ctx context.Context, studentID int64, code string) (models.LessonReferralAssignmentResult, error) {
	if r == nil || r.pool == nil || studentID <= 0 || !validStaffLessonReferralCode(code) {
		return models.LessonReferralAssignmentResult{}, ErrInvalidInput
	}
	if len(r.referralHMACKey) != 32 {
		return models.LessonReferralAssignmentResult{}, ErrInvalidState
	}
	digest := staffReferralLegacyCodeHMAC(r.referralHMACKey, code)
	ctx = withSystemAccess(ctx)
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return models.LessonReferralAssignmentResult{}, mapDatabaseError("begin lesson referral redemption", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var studentStatus string
	err = tx.QueryRow(ctx, `SELECT account_status FROM "user".students WHERE id = $1 FOR UPDATE`, studentID).Scan(&studentStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.LessonReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return models.LessonReferralAssignmentResult{}, mapDatabaseError("lock lesson referral student", err)
	}
	if studentStatus != "active" {
		return models.LessonReferralAssignmentResult{}, ErrInvalidState
	}

	result := models.LessonReferralAssignmentResult{}
	err = tx.QueryRow(ctx, `
		SELECT staff.id, referral.course_id, referral.lesson_id
		FROM "user".staff_lesson_referral_codes referral
		JOIN "user".staff_accounts staff ON staff.id = referral.staff_id
		WHERE referral.code_hmac = $1
		  AND staff.account_status = 'active'
		  AND EXISTS (
			  SELECT 1
			  FROM "user".staff_role_assignments assignment
			  JOIN "user".staff_roles role ON role.id = assignment.role_id
			  WHERE assignment.staff_id = staff.id
			    AND assignment.revoked_at IS NULL
			    AND role.role_code IN ('curator', 'administrator')
		  )
		FOR UPDATE OF staff
	`, digest).Scan(&result.CuratorStaffID, &result.CourseID, &result.LessonID)
	if errors.Is(err, pgx.ErrNoRows) {
		return models.LessonReferralAssignmentResult{}, ErrNotFound
	}
	if err != nil {
		return models.LessonReferralAssignmentResult{}, mapDatabaseError("resolve lesson referral owner", err)
	}

	var previousCuratorID int64
	var previousStatus string
	err = tx.QueryRow(ctx, `
		SELECT curator_staff_id, status
		FROM "user".student_curator_assignments
		WHERE student_id = $1
		ORDER BY assigned_at DESC, id DESC
		LIMIT 1
		FOR UPDATE
	`, studentID).Scan(&previousCuratorID, &previousStatus)
	if err == nil {
		if previousStatus != "active" || previousCuratorID != result.CuratorStaffID {
			return models.LessonReferralAssignmentResult{}, ErrConflict
		}
		result.AlreadyAssigned = true
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return models.LessonReferralAssignmentResult{}, mapDatabaseError("read prior lesson referral assignment", err)
	} else {
		if err := assignStudentCuratorTx(ctx, tx, studentID, result.CuratorStaffID, nil, pgtype.Int8{}, "student.curator.lesson_referral_assign"); err != nil {
			return models.LessonReferralAssignmentResult{}, err
		}
		result.Assigned = true
	}
	if err := tx.Commit(ctx); err != nil {
		return models.LessonReferralAssignmentResult{}, mapDatabaseError("commit lesson referral assignment", err)
	}
	return result, nil
}
