package domain

// StaffID and StudentID are internal identity identifiers. TelegramUserID is
// the stable external identifier; usernames are mutable and must never be used
// as account keys.
type StaffID int64
type StudentID int64
type TelegramUserID int64

func (id StaffID) Valid() bool        { return id > 0 }
func (id StudentID) Valid() bool      { return id > 0 }
func (id TelegramUserID) Valid() bool { return id > 0 }

type AccountStatus string

const (
	AccountStatusActive   AccountStatus = "active"
	AccountStatusInactive AccountStatus = "inactive"
	AccountStatusBlocked  AccountStatus = "blocked"
)

func (s AccountStatus) Valid() bool {
	return s == AccountStatusActive || s == AccountStatusInactive || s == AccountStatusBlocked
}

type StaffRole string

const (
	StaffRoleAdministrator StaffRole = "administrator"
	StaffRoleCurator       StaffRole = "curator"
)

func (r StaffRole) Valid() bool {
	return r == StaffRoleAdministrator || r == StaffRoleCurator
}

type MFAChallengeType string

const (
	MFAChallengeLogin  MFAChallengeType = "login"
	MFAChallengeEnroll MFAChallengeType = "enroll"
)

func (t MFAChallengeType) Valid() bool {
	return t == MFAChallengeLogin || t == MFAChallengeEnroll
}
