package authclient

import (
	"bytes"
	"context"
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

