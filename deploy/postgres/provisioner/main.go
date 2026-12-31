package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var keyIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func main() {
	if err := run(); err != nil {
		// The wrapped error contains only validation/connection/PostgreSQL
		// diagnostics. Secret contents and database URLs are never included.
		fmt.Fprintf(os.Stderr, "Platform context-key provisioning failed: %v\\n", err)
		os.Exit(1)
	}
}

func run() error {
	databaseURL, err := readSecretFile("PLATFORM_KEY_PROVISIONER_DATABASE_URL_FILE", false)
	if err != nil {
		return err
	}
	userKey, userKeyID, err := readScopedKey("PLATFORM_CONTEXT_HMAC_KEY_FILE", "PLATFORM_CONTEXT_KEY_ID_FILE")
	if err != nil {
		return err
	}
	authKey, authKeyID, err := readScopedKey("AUTH_ACTOR_CONTEXT_HMAC_KEY_FILE", "AUTH_ACTOR_CONTEXT_KEY_ID_FILE")
	if err != nil {
		return err
	}

	parsedURL, err := url.Parse(databaseURL)
	if err != nil || parsedURL.Scheme != "postgres" && parsedURL.Scheme != "postgresql" {
		return errors.New("invalid Platform key-provisioner database URL")
	}
	if parsedURL.User == nil || parsedURL.User.Username() != "platform_key_provisioner" || parsedURL.Path != "/tele_arch" {
		return errors.New("Platform key-provisioner URL has an unexpected database identity")
	}
	config, err := pgx.ParseConfig(databaseURL)
	if err != nil {
		return fmt.Errorf("parse Platform key-provisioner database URL: %w", err)
	}
	if config.User != "platform_key_provisioner" || config.Database != "tele_arch" {
		return errors.New("Platform key-provisioner database identity mismatch")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connection, err := pgx.ConnectConfig(ctx, config)
	if err != nil {
		return fmt.Errorf("connect to PostgreSQL as Platform key provisioner: %w", err)
	}
	defer func() {
		closeCtx, closeCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer closeCancel()
		_ = connection.Close(closeCtx)
	}()

	var previousValidUntil *time.Time
	if raw := strings.TrimSpace(os.Getenv("PLATFORM_CONTEXT_PREVIOUS_KEY_VALID_UNTIL")); raw != "" {
		parsed, parseErr := time.Parse(time.RFC3339, raw)
		if parseErr != nil {
			return errors.New("PLATFORM_CONTEXT_PREVIOUS_KEY_VALID_UNTIL must be RFC3339")
		}
		previousValidUntil = &parsed
	}

	if err := provisionKey(ctx, connection, userKeyID, userKey, []string{"student", "service", "system_operation"}, previousValidUntil); err != nil {
		return fmt.Errorf("provision User context key: %w", err)
	}
	// The Auth key is independently stored and is permitted to sign actor
	// contexts only. Provisioning it does not rotate or expire the User key.
	if err := provisionKey(ctx, connection, authKeyID, authKey, []string{"actor"}, previousValidUntil); err != nil {
		return fmt.Errorf("provision Auth actor context key: %w", err)
	}
	return nil
}

func provisionKey(ctx context.Context, connection *pgx.Conn, keyID string, key []byte, types []string, previousValidUntil *time.Time) error {
	var inserted bool
	err := connection.QueryRow(
		ctx,
		"SELECT platform.provision_security_context_key($1, $2, $3::text[], $4)",
		keyID,
		key,
		types,
		previousValidUntil,
	).Scan(&inserted)
	if err != nil {
		return err
	}
	if inserted {
		fmt.Printf("Provisioned Platform RLS key scope %v.\n", types)
	} else {
		fmt.Printf("Platform RLS key scope %v was already provisioned; key material is unchanged.\n", types)
	}
	return nil
}

func readScopedKey(keyEnvironment, idEnvironment string) ([]byte, string, error) {
	keyHex, err := readSecretFile(keyEnvironment, true)
	if err != nil {
		return nil, "", err
	}
	keyID, err := readSecretFile(idEnvironment, true)
	if err != nil {
		return nil, "", err
	}
	keyID = strings.TrimSpace(keyID)
	keyHex = strings.TrimSpace(keyHex)
	if !keyIDPattern.MatchString(keyID) {
		return nil, "", fmt.Errorf("%s is invalid", idEnvironment)
	}
	if len(keyHex) != 64 {
		return nil, "", fmt.Errorf("%s must contain 64 lowercase hexadecimal characters", keyEnvironment)
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return nil, "", fmt.Errorf("%s contains invalid key material", keyEnvironment)
	}
	return key, keyID, nil
}

func readSecretFile(environmentName string, rejectNewlines bool) (string, error) {
	path := strings.TrimSpace(os.Getenv(environmentName))
	if path == "" {
		return "", fmt.Errorf("%s is required", environmentName)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", fmt.Errorf("%s cannot be inspected", environmentName)
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s must reference a regular non-symlink file", environmentName)
	}
	permissions := info.Mode().Perm()
	if permissions&0027 != 0 {
		return "", fmt.Errorf("%s has unsafe file permissions", environmentName)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read", environmentName)
	}
	value := string(content)
	if rejectNewlines && strings.ContainsAny(value, "\r\n") {
		return "", fmt.Errorf("%s must contain a single line without a trailing newline", environmentName)
	}
	if strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%s is empty", environmentName)
	}
	return value, nil
}
