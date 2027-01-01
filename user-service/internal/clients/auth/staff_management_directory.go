package authclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type StaffManagementAccount struct {
	StaffID int64 `json:"staff_id"`
	Email string `json:"email"`
	AccountStatus string `json:"account_status"`
	MustChangePassword bool `json:"must_change_password"`
	MFAEnabled bool `json:"mfa_enabled"`
	MFALastResetAt *time.Time `json:"mfa_last_reset_at,omitempty"`
	MFALastResetBy string `json:"mfa_last_reset_by,omitempty"`
	Roles []string `json:"roles"`
	CreatedAt time.Time `json:"created_at"`
}

type staffManagementDirectoryResponse struct {
	APIVersion int `json:"api_version"`
	Accounts []StaffManagementAccount `json:"accounts"`
}

const maxStaffManagementDirectoryResponseBytes = 2 << 20

// ListStaffManagementAccounts reads Auth-owned lifecycle and security metadata.
// Auth independently validates actorStaffID as a current active administrator.
func (c *Client) ListStaffManagementAccounts(ctx context.Context, actorStaffID int64) ([]StaffManagementAccount, error) {
	if c == nil || c.baseURL == "" || c.token == "" || actorStaffID <= 0 {
		return nil, ErrUnauthorized
	}
	query := url.Values{}
	query.Set("actor_staff_id", strconv.FormatInt(actorStaffID, 10))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		c.baseURL+"/internal/v1/auth/staff/management-directory?"+query.Encode(), nil)
	if err != nil {
		return nil, fmt.Errorf("%w: create Auth management-directory request: %v", ErrUnavailable, err)
	}
	req.Header.Set("X-Internal-Service-Token", c.token)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, mapAuthHTTPError(resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxStaffManagementDirectoryResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("%w: read Auth management directory: %v", ErrUnavailable, err)
	}
	if len(body) > maxStaffManagementDirectoryResponseBytes {
		return nil, ErrUnavailable
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	var payload staffManagementDirectoryResponse
	if err := decoder.Decode(&payload); err != nil {
		return nil, fmt.Errorf("%w: decode Auth management directory: %v", ErrUnavailable, err)
	}
	if payload.APIVersion != 1 || payload.Accounts == nil || len(payload.Accounts) > 10000 {
		return nil, ErrUnavailable
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return nil, ErrUnavailable
	}

	seen := make(map[int64]struct{}, len(payload.Accounts))
	for _, account := range payload.Accounts {
		if account.StaffID <= 0 || account.Email == "" || len(account.Email) > 254 ||
			account.Email != strings.ToLower(strings.TrimSpace(account.Email)) ||
			(account.AccountStatus != "active" && account.AccountStatus != "inactive") ||
			account.Roles == nil || account.CreatedAt.IsZero() {
			return nil, ErrUnavailable
		}
		if _, exists := seen[account.StaffID]; exists {
			return nil, ErrUnavailable
		}
		seen[account.StaffID] = struct{}{}
		for _, role := range account.Roles {
			if role != "administrator" && role != "curator" {
				return nil, ErrUnavailable
			}
		}
	}
	return payload.Accounts, nil
}
