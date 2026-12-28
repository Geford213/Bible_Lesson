package authclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const staffAuthorizationContractVersion = "1"

type StaffAuthorizationSnapshot struct {
	StaffID                int64    `json:"staff_id"`
	AuthStatus             string   `json:"auth_status"`
	RoleCodes              []string `json:"role_codes"`
	AuthorizationRevision int64    `json:"authorization_revision"`
	LoginEmail             string   `json:"login_email"`
}

type staffRoleCommand struct {
	APIVersion                   int    `json:"api_version"`
	ActorStaffID                 int64  `json:"actor_staff_id"`
	ExpectedAuthorizationRevision int64  `json:"expected_authorization_revision"`
	TargetStaffID                int64  `json:"target_staff_id"`
	RoleCode                     string `json:"role_code"`
	IdempotencyKey               string `json:"idempotency_key"`
	RequestID                    string `json:"request_id"`
	CorrelationID                string `json:"correlation_id"`
}

func (c *Client) GetStaffAuthorizationSnapshot(ctx context.Context, staffID int64) (StaffAuthorizationSnapshot, error) {
	var snapshot StaffAuthorizationSnapshot
	if c == nil || c.baseURL == "" || c.token == "" || staffID <= 0 {
		return snapshot, ErrUnavailable
	}
	path := "/internal/v1/auth/staff/accounts/" + strconv.FormatInt(staffID, 10) + "/authorization"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+path, nil)
	if err != nil {
		return snapshot, fmt.Errorf("%w: create Auth authorization snapshot request: %v", ErrUnavailable, err)
	}
	requestIDBytes := make([]byte, 16)
	if _, err := rand.Read(requestIDBytes); err != nil {
		return snapshot, fmt.Errorf("%w: generate Auth snapshot request ID: %v", ErrUnavailable, err)
	}
	requestID := hex.EncodeToString(requestIDBytes)
	req.Header.Set("X-Internal-Service-Token", c.token)
	req.Header.Set("X-Contract-Version", staffAuthorizationContractVersion)
	req.Header.Set("X-Request-ID", requestID)
	req.Header.Set("X-Correlation-ID", requestID)
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return snapshot, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return snapshot, ErrUnauthorized
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return snapshot, fmt.Errorf("%w: Auth authorization snapshot returned HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: invalid Auth authorization snapshot response", ErrUnavailable)
	}
	if snapshot.StaffID != staffID || snapshot.AuthorizationRevision <= 0 ||
		(snapshot.AuthStatus != "active" && snapshot.AuthStatus != "inactive" && snapshot.AuthStatus != "disabled") {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: invalid Auth authorization snapshot claims", ErrUnavailable)
	}
	for _, role := range snapshot.RoleCodes {
		if role != "administrator" && role != "curator" {
			return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: unknown Auth role code", ErrUnavailable)
		}
	}
	return snapshot, nil
}

func (c *Client) GrantStaffRole(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "grant", actorID, expectedRevision, targetID, roleCode)
}

func (c *Client) RevokeStaffRole(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "revoke", actorID, expectedRevision, targetID, roleCode)
}

func (c *Client) changeStaffRole(
	ctx context.Context,
	operation string,
	actorID, expectedRevision, targetID int64,
	roleCode string,
) (StaffAuthorizationSnapshot, error) {
	var snapshot StaffAuthorizationSnapshot
	if c == nil || c.baseURL == "" || c.token == "" ||
		actorID <= 0 || targetID <= 0 || actorID == targetID ||
		expectedRevision <= 0 || (roleCode != "administrator" && roleCode != "curator") ||
		(operation != "grant" && operation != "revoke") {
		return snapshot, ErrUnauthorized
	}

	// Deterministic over the optimistic-concurrency tuple: retries of the same
	// command reuse the same idempotency key instead of duplicating a role change.
	material := strings.Join([]string{
		"auth-staff-role-v1", operation,
		strconv.FormatInt(actorID, 10),
		strconv.FormatInt(expectedRevision, 10),
		strconv.FormatInt(targetID, 10),
		roleCode,
	}, "|")
	sum := sha256.Sum256([]byte(material))
	idempotencyKey := hex.EncodeToString(sum[:])
	request := staffRoleCommand{
		APIVersion: 1,
		ActorStaffID: actorID,
		ExpectedAuthorizationRevision: expectedRevision,
		TargetStaffID: targetID,
		RoleCode: roleCode,
		IdempotencyKey: idempotencyKey,
		RequestID: idempotencyKey,
		CorrelationID: idempotencyKey,
	}
	body, err := json.Marshal(request)
	if err != nil {
		return snapshot, err
	}
	path := "/internal/v1/auth/staff/authorization/roles/" + url.PathEscape(operation)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return snapshot, fmt.Errorf("%w: create Auth role command: %v", ErrUnavailable, err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Internal-Service-Token", c.token)
	req.Header.Set("X-Contract-Version", staffAuthorizationContractVersion)
	req.Header.Set("Idempotency-Key", idempotencyKey)
	req.Header.Set("X-Request-ID", idempotencyKey)
	req.Header.Set("X-Correlation-ID", idempotencyKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return snapshot, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return snapshot, ErrUnauthorized
	}
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusPreconditionFailed {
		return snapshot, fmt.Errorf("%w: Auth rejected stale authorization revision", ErrAuthorizationRevisionConflict)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return snapshot, fmt.Errorf("%w: Auth role command returned HTTP %d", ErrUnavailable, resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(&snapshot); err != nil {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: invalid Auth role command response", ErrUnavailable)
	}
	if snapshot.StaffID != targetID || snapshot.AuthorizationRevision <= 0 ||
		(snapshot.AuthStatus != "active" && snapshot.AuthStatus != "inactive" && snapshot.AuthStatus != "disabled") {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: invalid post-command authorization snapshot", ErrUnavailable)
	}
	hasRequestedRole := false
	for _, role := range snapshot.RoleCodes {
		if role != "administrator" && role != "curator" {
			return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: unknown role code in Auth response", ErrUnavailable)
		}
		if role == roleCode {
			hasRequestedRole = true
		}
	}
	if (operation == "grant" && !hasRequestedRole) || (operation == "revoke" && hasRequestedRole) {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: Auth response does not reflect the requested role change", ErrUnavailable)
	}
	return snapshot, nil
}
