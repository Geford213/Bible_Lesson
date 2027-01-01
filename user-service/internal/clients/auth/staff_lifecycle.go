package authclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return mapAuthHTTPError(resp.StatusCode)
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

// ResetStaffPasswordWithIdempotencyKey forwards the browser's stable command
// identity to Auth; callers must retain the key until the password is safely handed over.
func (c *Client) ResetStaffPasswordWithIdempotencyKey(ctx context.Context, actorID, targetID int64, key string) (string, error) {
	if actorID <= 0 || targetID <= 0 || len(key) != 64 {
		return "", ErrUnauthorized
	}
	var result struct { TemporaryPassword string `json:"temporary_password"` }
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(targetID, 10) + "/password/reset"
	if err := c.post(ctx, path, map[string]any{
		"actor_staff_id": actorID, "idempotency_key": strings.ToLower(strings.TrimSpace(key)),
	}, &result); err != nil {
		return "", err
	}
	if len(result.TemporaryPassword) < 32 { return "", ErrUnavailable }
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



type BootstrapAdministratorResult struct {
	Initialized           bool     `json:"initialized"`
	Created               bool     `json:"created"`
	StaffID               int64    `json:"staff_id"`
	AuthStatus            string   `json:"auth_status"`
	RoleCodes             []string `json:"role_codes"`
	Permissions           []string `json:"permissions"`
	AuthorizationRevision int64    `json:"authorization_revision"`
	LoginEmail            string   `json:"login_email"`
}

// BootstrapAdministrator asks Auth to create the first administrator only if
// no administrator-role assignment has ever existed. Unrelated staff accounts
// do not block first-admin setup; existing accounts and passwords are never promoted or replaced.
func (c *Client) BootstrapAdministrator(
	ctx context.Context,
	email string,
	password string,
) (BootstrapAdministratorResult, error) {
	var result BootstrapAdministratorResult
	err := c.post(ctx, "/internal/v1/auth/staff/bootstrap/administrator", map[string]string{
		"email":    email,
		"password": password,
	}, &result)
	if err != nil {
		return BootstrapAdministratorResult{}, err
	}
	if !result.Initialized {
		return result, nil
	}
	if result.StaffID <= 0 || result.AuthStatus != "active" ||
		result.AuthorizationRevision <= 0 ||
		!containsRole(result.RoleCodes, "administrator") ||
		strings.ToLower(strings.TrimSpace(result.LoginEmail)) != strings.ToLower(strings.TrimSpace(email)) {
		return BootstrapAdministratorResult{}, ErrUnavailable
	}
	return result, nil
}

// ProvisionStaffAccountWithIdempotencyKey forwards the stable create-operation
// identity to Auth. The key must be reused by callers when retrying after a timeout.
func (c *Client) ProvisionStaffAccountWithIdempotencyKey(
	ctx context.Context, actorID int64, displayName, email, roleCode, idempotencyKey string,
) (StaffAccountProvision, error) {
	var result StaffAccountProvision
	if c == nil || actorID <= 0 || len(idempotencyKey) != 64 { return result, ErrUnavailable }
	if err := c.post(ctx, "/internal/v1/auth/staff/accounts/provision-idempotent", map[string]any{
		"actor_staff_id": actorID, "display_name": strings.TrimSpace(displayName),
		"email": strings.ToLower(strings.TrimSpace(email)), "role_code": roleCode,
		"idempotency_key": strings.ToLower(strings.TrimSpace(idempotencyKey)),
	}, &result); err != nil { return StaffAccountProvision{}, err }
	if result.StaffID <= 0 || len(result.TemporaryPassword) < 32 ||
		(result.AccountStatus != "" && result.AccountStatus != "inactive") { return StaffAccountProvision{}, ErrUnavailable }
	result.AccountStatus = "inactive"
	return result, nil
}


// ActivateStaffAccountForProvisioning replays the exact Auth onboarding
// activation command. The returned marker is durable even if the account was
// subsequently deactivated by another administrator.
func (c *Client) ActivateStaffAccountForProvisioning(
	ctx context.Context,
	actorID, targetID int64,
	idempotencyKey string,
) (bool, error) {
	if c == nil || actorID <= 0 || targetID <= 0 || len(idempotencyKey) != 64 {
		return false, ErrUnauthorized
	}
	var result struct {
		ActivationCompleted bool `json:"activation_completed"`
	}
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(targetID, 10) + "/provisioning/activate"
	if err := c.post(ctx, path, map[string]any{
		"actor_staff_id": actorID,
		"idempotency_key": strings.ToLower(strings.TrimSpace(idempotencyKey)),
	}, &result); err != nil {
		return false, err
	}
	if !result.ActivationCompleted {
		return false, ErrUnavailable
	}
	return true, nil
}
