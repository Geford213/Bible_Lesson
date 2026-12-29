package authclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const staffAuthorizationContractVersion = "1"
const maxStaffAuthorizationSnapshotBytes = 64 << 10

type StaffAuthorizationSnapshot struct {
	APIVersion             int      `json:"api_version"`
	StaffID                int64    `json:"staff_id"`
	AuthStatus             string   `json:"auth_status"`
	RoleCodes              []string `json:"role_codes"`
	Permissions            []string `json:"permissions"`
	AuthorizationRevision    int64    `json:"authorization_revision"`
	CommandResultingRevision int64    `json:"command_resulting_revision,omitempty"`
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


func mapStaffAuthorizationHTTPError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusForbidden:
		return ErrForbidden
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return ErrInvalidInput
	case http.StatusConflict, http.StatusPreconditionFailed:
		return ErrAuthorizationRevisionConflict
	default:
		return fmt.Errorf("%w: Auth staff authorization endpoint returned HTTP %d", ErrUnavailable, status)
	}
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return snapshot, mapStaffAuthorizationHTTPError(resp.StatusCode)
	}
	if err := decodeAndValidateStaffAuthorizationSnapshot(resp, staffID, &snapshot); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	return snapshot, nil
}

func (c *Client) GrantStaffRole(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "grant", actorID, expectedRevision, targetID, roleCode, "")
}

func (c *Client) RevokeStaffRole(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "revoke", actorID, expectedRevision, targetID, roleCode, "")
}


// GrantStaffRoleWithIdempotencyKey reuses a caller-persisted command key across
// timeouts, process restarts, and retries, independent of a newly read target revision.
func (c *Client) GrantStaffRoleWithIdempotencyKey(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode, idempotencyKey string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "grant", actorID, expectedRevision, targetID, roleCode, idempotencyKey)
}

// RevokeStaffRoleWithIdempotencyKey reuses a caller-persisted command key across
// timeouts, process restarts, and retries, independent of a newly read target revision.
func (c *Client) RevokeStaffRoleWithIdempotencyKey(
	ctx context.Context,
	actorID, expectedRevision, targetID int64,
	roleCode, idempotencyKey string,
) (StaffAuthorizationSnapshot, error) {
	return c.changeStaffRole(ctx, "revoke", actorID, expectedRevision, targetID, roleCode, idempotencyKey)
}

func (c *Client) changeStaffRole(
	ctx context.Context,
	operation string,
	actorID, expectedRevision, targetID int64,
	roleCode string,
	providedIdempotencyKey string,
) (StaffAuthorizationSnapshot, error) {
	var snapshot StaffAuthorizationSnapshot
	if c == nil || c.baseURL == "" || c.token == "" ||
		actorID <= 0 || targetID <= 0 || actorID == targetID ||
		expectedRevision <= 0 || (roleCode != "administrator" && roleCode != "curator") ||
		(operation != "grant" && operation != "revoke") {
		return snapshot, ErrUnauthorized
	}

	idempotencyKey := strings.ToLower(strings.TrimSpace(providedIdempotencyKey))
	if idempotencyKey == "" {
		// Compatibility path for internal onboarding callers that have not yet
		// adopted a durable User command record. Public role mutations must use
		// the explicit, persisted key methods above.
		material := strings.Join([]string{
			"auth-staff-role-v1", operation,
			strconv.FormatInt(actorID, 10),
			strconv.FormatInt(expectedRevision, 10),
			strconv.FormatInt(targetID, 10),
			roleCode,
		}, "|")
		sum := sha256.Sum256([]byte(material))
		idempotencyKey = hex.EncodeToString(sum[:])
	} else if len(idempotencyKey) != 64 {
		return snapshot, ErrInvalidInput
	} else if _, err := hex.DecodeString(idempotencyKey); err != nil {
		return snapshot, ErrInvalidInput
	}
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
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return snapshot, mapStaffAuthorizationHTTPError(resp.StatusCode)
	}
	if err := decodeAndValidateStaffAuthorizationSnapshot(resp, targetID, &snapshot); err != nil {
		return StaffAuthorizationSnapshot{}, err
	}
	commandRevisionDelta := snapshot.CommandResultingRevision - expectedRevision
	if snapshot.CommandResultingRevision <= 0 ||
		commandRevisionDelta < 0 || commandRevisionDelta > 1 ||
		snapshot.AuthorizationRevision < snapshot.CommandResultingRevision {
		return StaffAuthorizationSnapshot{}, fmt.Errorf("%w: Auth response has an invalid command result revision", ErrUnavailable)
	}
	// RoleCodes and AuthorizationRevision describe the current target snapshot,
	// which may have advanced after this command. CommandResultingRevision is
	// the immutable result bound to this idempotency key; do not infer command
	// success from whether the role is still present in a later snapshot.
	return snapshot, nil
}


// decodeAndValidateStaffAuthorizationSnapshot rejects incomplete, malformed,
// oversized, version-mismatched, or ambiguous JSON before any Auth-derived
// authorization state can be accepted by User.
func decodeAndValidateStaffAuthorizationSnapshot(
	resp *http.Response,
	expectedStaffID int64,
	snapshot *StaffAuthorizationSnapshot,
) error {
	if resp == nil || snapshot == nil {
		return fmt.Errorf("%w: missing Auth authorization response", ErrUnavailable)
	}
	mediaType, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return fmt.Errorf("%w: Auth authorization response is not JSON", ErrUnavailable)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxStaffAuthorizationSnapshotBytes+1))
	if err != nil || len(raw) > maxStaffAuthorizationSnapshotBytes {
		return fmt.Errorf("%w: Auth authorization snapshot exceeds the response limit", ErrUnavailable)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(snapshot); err != nil {
		return fmt.Errorf("%w: malformed Auth authorization snapshot", ErrUnavailable)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("%w: Auth authorization snapshot contains trailing data", ErrUnavailable)
	}
	if snapshot.APIVersion != 1 || snapshot.StaffID != expectedStaffID ||
		snapshot.AuthorizationRevision <= 0 ||
		(snapshot.AuthStatus != "active" && snapshot.AuthStatus != "inactive" && snapshot.AuthStatus != "disabled") ||
		len(snapshot.LoginEmail) == 0 || len(snapshot.LoginEmail) > 254 ||
		strings.TrimSpace(snapshot.LoginEmail) != snapshot.LoginEmail ||
		snapshot.RoleCodes == nil || snapshot.Permissions == nil ||
		len(snapshot.RoleCodes) > 16 || len(snapshot.Permissions) > 256 {
		return fmt.Errorf("%w: incomplete or invalid Auth authorization snapshot claims", ErrUnavailable)
	}
	seenRoles := make(map[string]struct{}, len(snapshot.RoleCodes))
	for _, role := range snapshot.RoleCodes {
		if role != "administrator" && role != "curator" {
			return fmt.Errorf("%w: unknown Auth role code", ErrUnavailable)
		}
		if _, exists := seenRoles[role]; exists {
			return fmt.Errorf("%w: duplicate Auth role code", ErrUnavailable)
		}
		seenRoles[role] = struct{}{}
	}
	seenPermissions := make(map[string]struct{}, len(snapshot.Permissions))
	for _, permission := range snapshot.Permissions {
		if !validAuthPermissionCode(permission) {
			return fmt.Errorf("%w: invalid Auth permission code", ErrUnavailable)
		}
		if _, exists := seenPermissions[permission]; exists {
			return fmt.Errorf("%w: duplicate Auth permission code", ErrUnavailable)
		}
		seenPermissions[permission] = struct{}{}
	}
	return nil
}

func validAuthPermissionCode(code string) bool {
	if len(code) == 0 || len(code) > 128 || code[0] < 'a' || code[0] > 'z' {
		return false
	}
	for i := 1; i < len(code); i++ {
		ch := code[i]
		if !((ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '.') {
			return false
		}
	}
	return true
}
