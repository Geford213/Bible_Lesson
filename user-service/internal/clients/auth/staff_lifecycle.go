package authclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

type StaffAccountProvision struct {
	StaffID int64 `json:"staff_id"`
	TemporaryPassword string `json:"temporary_password"`
	AccountStatus string `json:"account_status"`
}

func (c *Client) patch(ctx context.Context, path string, input any) error {
	if c == nil || c.baseURL == "" || c.token == "" {
		return ErrUnavailable
	}
	body, err := json.Marshal(input)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Service-Token", c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("%w: auth endpoint returned %d", ErrUnavailable, resp.StatusCode)
	}
	return nil
}

func (c *Client) ProvisionStaffAccount(ctx context.Context, displayName, email string) (StaffAccountProvision, error) {
	var result StaffAccountProvision
	err := c.post(ctx, "/internal/v1/auth/staff/accounts/provision", map[string]string{
		"display_name": displayName,
		"email": email,
	}, &result)
	if err != nil {
		return result, err
	}
	if result.StaffID <= 0 || result.TemporaryPassword == "" || result.AccountStatus != "inactive" {
		return StaffAccountProvision{}, ErrUnavailable
	}
	return result, nil
}

func (c *Client) ResetStaffPassword(ctx context.Context, actorID, targetID int64) (string, error) {
	if actorID <= 0 || targetID <= 0 {
		return "", ErrUnauthorized
	}
	var result struct {
		TemporaryPassword string `json:"temporary_password"`
	}
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(targetID, 10) + "/password/reset"
	if err := c.post(ctx, path, map[string]int64{"actor_staff_id": actorID}, &result); err != nil {
		return "", err
	}
	if result.TemporaryPassword == "" {
		return "", ErrUnavailable
	}
	return result.TemporaryPassword, nil
}

func (c *Client) SetStaffAccountStatus(ctx context.Context, actorID, targetID int64, status string) error {
	if actorID <= 0 || targetID <= 0 {
		return ErrUnauthorized
	}
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(targetID, 10) + "/status"
	return c.patch(ctx, path, map[string]any{"actor_staff_id": actorID, "account_status": status})
}

func (c *Client) ResetStaffMFAByAdmin(
	ctx context.Context,
	actorID, targetID int64,
	sessionToken, currentPassword, totpCode, confirmationEmail, reason string,
) error {
	if actorID <= 0 || targetID <= 0 || sessionToken == "" {
		return ErrUnauthorized
	}
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(targetID, 10) + "/mfa/reset"
	return c.post(ctx, path, map[string]any{
		"actor_staff_id": actorID,
		"session_token": sessionToken,
		"current_password": currentPassword,
		"totp_code": totpCode,
		"confirmation_email": confirmationEmail,
		"reason": reason,
	}, nil)
}


type StaffAuthorizationSnapshot struct {
	StaffID int64 `json:"staff_id"`
	AuthStatus string `json:"auth_status"`
	RoleCodes []string `json:"role_codes"`
	AuthorizationRevision int64 `json:"authorization_revision"`
	LoginEmail string `json:"login_email"`
}

type staffRoleMutationRequest struct {
	SchemaVersion int `json:"schema_version"`
	ActorStaffID int64 `json:"actor_staff_id"`
	ActorAuthorizationRevision int64 `json:"actor_authorization_revision"`
	TargetStaffID int64 `json:"target_staff_id"`
	RoleCode string `json:"role_code"`
	IdempotencyKey string `json:"idempotency_key"`
}

// roleMutationID creates a high-entropy idempotency key for one internal
// command. Auth stores it with the role mutation result to make retries safe.
func roleMutationID() (string, error) {
	var raw [24]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate Auth role mutation idempotency key: %w", err)
	}
	return hex.EncodeToString(raw[:]), nil
}

func validateRoleSnapshot(snapshot StaffAuthorizationSnapshot, staffID int64) error {
	if snapshot.StaffID != staffID || snapshot.AuthorizationRevision <= 0 ||
		(snapshot.AuthStatus != "inactive" && snapshot.AuthStatus != "active" && snapshot.AuthStatus != "disabled") {
		return ErrUnavailable
	}
	for _, role := range snapshot.RoleCodes {
		if role != "administrator" && role != "curator" {
			return ErrUnavailable
		}
	}
	return nil
}

// GrantStaffRole invokes the Auth-owned authorization contract; User never
// inserts into auth.staff_role_assignments or changes Auth security revisions.
func (c *Client) GrantStaffRole(ctx context.Context, actorID, actorRevision, targetID int64, roleCode string) (StaffAuthorizationSnapshot, error) {
	return c.mutateStaffRole(ctx, "/internal/v1/auth/staff/roles/grant", actorID, actorRevision, targetID, roleCode)
}

// RevokeStaffRole invokes the Auth-owned authorization contract.
func (c *Client) RevokeStaffRole(ctx context.Context, actorID, actorRevision, targetID int64, roleCode string) (StaffAuthorizationSnapshot, error) {
	return c.mutateStaffRole(ctx, "/internal/v1/auth/staff/roles/revoke", actorID, actorRevision, targetID, roleCode)
}

func (c *Client) mutateStaffRole(ctx context.Context, path string, actorID, actorRevision, targetID int64, roleCode string) (StaffAuthorizationSnapshot, error) {
	if actorID <= 0 || actorRevision <= 0 || targetID <= 0 || actorID == targetID ||
		(roleCode != "administrator" && roleCode != "curator") {
		return StaffAuthorizationSnapshot{}, ErrUnauthorized
	}
	idempotencyKey, err := roleMutationID()
	if err != nil {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	request := staffRoleMutationRequest{
		SchemaVersion: 1,
		ActorStaffID: actorID,
		ActorAuthorizationRevision: actorRevision,
		TargetStaffID: targetID,
		RoleCode: roleCode,
		IdempotencyKey: idempotencyKey,
	}
	var response struct {
		Authorization StaffAuthorizationSnapshot `json:"authorization"`
	}
	if err := c.post(ctx, path, request, &response); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	if err := validateRoleSnapshot(response.Authorization, targetID); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	return response.Authorization, nil
}

// GetStaffAuthorizationSnapshot returns an Auth-signed/versioned read contract.
// Its result is cached in User only as a non-authoritative projection.
func (c *Client) GetStaffAuthorizationSnapshot(ctx context.Context, staffID int64) (StaffAuthorizationSnapshot, error) {
	if staffID <= 0 {
		return StaffAuthorizationSnapshot{}, ErrUnauthorized
	}
	var response struct {
		Authorization StaffAuthorizationSnapshot `json:"authorization"`
	}
	if err := c.post(ctx, "/internal/v1/auth/staff/authorization/snapshot", map[string]any{
		"schema_version": 1,
		"staff_id": staffID,
	}, &response); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	if err := validateRoleSnapshot(response.Authorization, staffID); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	return response.Authorization, nil
}
