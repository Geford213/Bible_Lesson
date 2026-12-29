package main

import (
	"fmt"
	"net/url"
	"strings"
)

const (
	databaseURLEnv     = "TELE_ARCH_MIGRATOR_DATABASE_URL"
	databaseURLFileEnv = "TELE_ARCH_MIGRATOR_DATABASE_URL_FILE"
	migrationRole      = "tele_arch_migrator"
	migrationDatabase  = "tele_arch"
)

type envLookup func(string) (string, bool)
type fileReader func(string) ([]byte, error)

// databaseURLFromEnvironment reads only the two supported secret sources.
// It intentionally does not consult DATABASE_URL or any runtime-service
// connection variable.
func databaseURLFromEnvironment(lookup envLookup, readFile fileReader) (string, error) {
	inlineURL, inlineSet := lookup(databaseURLEnv)
	filePath, fileSet := lookup(databaseURLFileEnv)
	if inlineSet && fileSet {
		return "", fmt.Errorf("set only one of %s or %s", databaseURLEnv, databaseURLFileEnv)
	}
	if !inlineSet && !fileSet {
		return "", fmt.Errorf("database connection is not configured: set %s or %s", databaseURLEnv, databaseURLFileEnv)
	}

	var databaseURL string
	switch {
	case inlineSet:
		databaseURL = strings.TrimSpace(inlineURL)
	case fileSet:
		filePath = strings.TrimSpace(filePath)
		if filePath == "" {
			return "", fmt.Errorf("%s is set but its file path is empty", databaseURLFileEnv)
		}
		raw, err := readFile(filePath)
		if err != nil {
			return "", fmt.Errorf("read migration database secret file: %w", err)
		}
		databaseURL = strings.TrimSpace(string(raw))
	}
	if databaseURL == "" {
		return "", fmt.Errorf("migration database URL is empty")
	}
	if err := validateDatabaseURL(databaseURL); err != nil {
		return "", err
	}
	return databaseURL, nil
}

// validateDatabaseURL rejects runtime credentials and other databases before
// dialing. NewRunner still checks the effective PostgreSQL session identity.
func validateDatabaseURL(databaseURL string) error {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return fmt.Errorf("migration database URL is malformed")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return fmt.Errorf("migration database URL must use the postgres or postgresql scheme")
	}
	if parsed.User == nil {
		return fmt.Errorf("migration database URL must authenticate as %s", migrationRole)
	}
	username, _ := parsed.User.Username()
	if username != migrationRole {
		return fmt.Errorf("migration database URL must authenticate as %s", migrationRole)
	}
	if strings.TrimPrefix(parsed.Path, "/") != migrationDatabase || strings.Count(parsed.Path, "/") != 1 {
		return fmt.Errorf("migration database URL must select database %s", migrationDatabase)
	}
	if parsed.Fragment != "" {
		return fmt.Errorf("migration database URL must not contain a fragment")
	}
	return nil
}
