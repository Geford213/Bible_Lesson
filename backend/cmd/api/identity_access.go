package main

import (
	"context"
	"fmt"

	"github.com/Quantum103/Telegramm-Bot/backend/internal/config"
	"github.com/Quantum103/Telegramm-Bot/backend/internal/database"
	identityclock "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/clock"
	identitycrypto "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/crypto"
	identitypostgres "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/postgres"
	identityredis "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/redis"
	identitytelegram "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/adapters/telegram"
	identityapi "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/api"
	identityapplication "github.com/Quantum103/Telegramm-Bot/backend/internal/modules/identityaccess/application"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// newIdentityAccessServices is the Composition Root for the Identity & Access
// module. It constructs every adapter and use case here; delivery adapters
// receive only the module's public API bundle.
func newIdentityAccessServices(
	cfg config.Config,
	pools *database.Pools,
	redisClient *redis.Client,
	mfaEncryptionKey []byte,
) (*identityapi.Services, error) {
	if pools == nil || pools.Runtime == nil || pools.System == nil || redisClient == nil {
		return nil, fmt.Errorf("Identity & Access infrastructure is incomplete")
	}

	clock := identityclock.SystemClock{}
	passwords := identitycrypto.Passwords{}
	tokens := identitycrypto.OpaqueTokens{}

	secretCipher, err := identitycrypto.NewMFASecretCipher(mfaEncryptionKey)
	if err != nil {
		return nil, fmt.Errorf("configure Identity & Access MFA encryption: %w", err)
	}
	// The legacy trusted-device cookie was signed with this same stable key and
	// domain-separated HMAC. Reusing it keeps already trusted browsers valid.
	trustedDevices, err := identitycrypto.NewTrustedDeviceTokens(mfaEncryptionKey, clock)
	if err != nil {
		return nil, fmt.Errorf("configure Identity & Access trusted devices: %w", err)
	}

	staffAuthRepository := identitypostgres.NewStaffAuth(pools.System)
	staffCredentials := identitypostgres.NewStaffCredentials(pools.System)
	staffAccounts := identitypostgres.NewStaffAccounts(pools.System)
	studentIdentity := identitypostgres.NewStudentIdentityRepository(pools.Runtime, pools.System)
	studentAccess := identitypostgres.NewStudentAccessRepository(pools.Runtime)
	miniAppSessions := identityredis.NewMiniAppSessions(redisClient, clock)

	staffAuthentication, err := identityapplication.NewStaffAuthenticationService(
		staffCredentials, staffAuthRepository, staffAuthRepository,
		passwords, tokens, secretCipher, trustedDevices, clock,
	)
	if err != nil {
		return nil, fmt.Errorf("configure Identity & Access staff authentication: %w", err)
	}
	studentIdentityService := identityapplication.NewStudentIdentityService(studentIdentity)
	studentAccessService := identityapplication.NewStudentAccessService(studentAccess)
	studentSessionService := identityapplication.NewStudentSessionService(
		identitytelegram.NewWebAppVerifier(cfg.TelegramBotToken),
		miniAppSessions, tokens, clock,
	)
	staffPasswordService := identityapplication.NewStaffPasswordService(staffCredentials, passwords)
	staffAccountService := identityapplication.NewStaffAccountService(staffAccounts, passwords, tokens)
	staffRoleService := identityapplication.NewStaffRoleService(identitypostgres.NewStaffRoles(pools.System))
	staffMFAService := identityapplication.NewStaffMFAService(
		staffCredentials, staffAuthRepository, staffAccounts,
		passwords, tokens, secretCipher, clock,
	)
	staffAuditService := identityapplication.NewStaffAuditService(identitypostgres.NewStaffAudit(pools.System))

	return &identityapi.Services{
		StaffAuthentication: identityapi.NewStaffAuthenticationFacade(staffAuthentication),
		StaffPasswords:      identityapi.NewStaffPasswordFacade(staffPasswordService),
		StudentIdentity:     identityapi.NewStudentIdentityFacade(studentIdentityService),
		StudentAccess:       identityapi.NewStudentAccessFacade(studentAccessService),
		StudentSessions:     identityapi.NewStudentSessionFacade(studentSessionService),
		StaffAccounts:       identityapi.NewStaffAccountFacade(staffAccountService),
		StaffRoles:          identityapi.NewStaffRoleFacade(staffRoleService),
		StaffMFA:            identityapi.NewStaffMFAFacade(staffMFAService),
		StaffAudit:          identityapi.NewStaffAuditFacade(staffAuditService),
	}, nil
}

// identityAccessAuditDatabase keeps pgxpool's established health check and
// append-only audit writer while routing audit reads through the module API.
type identityAccessAuditDatabase struct {
	*pgxpool.Pool
	audit identityapi.StaffAuditAdministration
}

func (d *identityAccessAuditDatabase) ListStaffAuditEvents(
	ctx context.Context,
	command identityapi.ListStaffAuditEventsCommand,
) (identityapi.StaffAuditPage, error) {
	if d == nil || d.audit == nil {
		return identityapi.StaffAuditPage{}, fmt.Errorf("Identity & Access audit reader is unavailable")
	}
	return d.audit.ListStaffAuditEvents(ctx, command)
}
