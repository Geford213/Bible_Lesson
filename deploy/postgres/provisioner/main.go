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
		fmt.Fprintln(os.Stderr, "Platform context-key provisioning failed.")
		os.Exit(1)
	}
}

func run() error {
	databaseURL, err := readSecretFile("PLATFORM_KEY_PROVISIONER_DATABASE_URL_FILE", false)
	if err != nil {
		return err
	}
	keyHex, err := readSecretFile("PLATFORM_CONTEXT_HMAC_KEY_FILE", true)
	if err != nil {
		return err
	}
	keyID, err := readSecretFile("PLATFORM_CONTEXT_KEY_ID_FILE", true)
	if err != nil {
		return err
	}

	keyID = strings.TrimSpace(keyID)
	keyHex = strings.TrimSpace(keyHex)
	if !keyIDPattern.MatchString(keyID) {
		return errors.New("invalid Platform context key ID")
	}
	if len(keyHex) != 64 {
		return errors.New("Platform context key must contain 64 lowercase hexadecimal characters")
	}
	key, err := hex.DecodeString(keyHex)
	if err != nil || len(key) != 32 {
		return errors.New("invalid Platform context key encoding")
	}

	parsedURL, err := url.Parse(databaseURL)
	if err != nil || parsedURL.Scheme != "postgres" && parsedURL.Scheme != "postgresql" {
		return errors.New("invalid Platform key-provisioner database URL")
	}
	if parsedURL.User == nil {
		return errors.New("Platform key-provisioner URL has no database user")
	}
	username := parsedURL.User.Username()
	if username != "platform_key_provisioner" || parsedURL.Path != "/tele_arch" {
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

	var inserted bool
	err = connection.QueryRow(
		ctx,
		"SELECT platform.provision_security_context_key($1, $2, $3)",
		keyID,
		key,
		previousValidUntil,
	).Scan(&inserted)
	if err != nil {
		return fmt.Errorf("call Platform key-provisioning function: %w", err)
	}
	if inserted {
		fmt.Println("Platform context key provisioned.")
	} else {
		fmt.Println("Platform context key was already provisioned; persistent key material is unchanged.")
	}
	return nil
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
