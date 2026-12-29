package postgres

import (
	"fmt"
	"strings"
	"unicode"
)

// validateTransactionalSQL rejects known statements that can escape or break
// the runner's explicit per-migration transaction. This is a narrow SQL lexer,
// not a migration parser; filename parsing and checksum calculation remain in
// catalog. Quoted strings, identifiers, comments, and dollar-quoted function
// bodies are skipped so keywords in data or procedural bodies are not treated
// as top-level SQL commands.
func validateTransactionalSQL(sql string) error {
	// The history is append-only and belongs to the runner. Migrations may not
	// read, mutate, replace, or smuggle a dynamic reference to that table.
	if strings.Contains(strings.ToLower(sql), historyTable) {
		return fmt.Errorf("%w: migration SQL must not reference the migration history table", ErrUnsupportedMigrationSQL)
	}
	statements, err := topLevelSQLStatements(sql)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnsupportedMigrationSQL, err)
	}
	for _, tokens := range statements {
		if len(tokens) == 0 {
			continue
		}
		first := tokens[0]
		second := tokenAt(tokens, 1)
		third := tokenAt(tokens, 2)

		switch first {
		case "BEGIN", "COMMIT", "END", "ROLLBACK", "ABORT", "SAVEPOINT", "RELEASE":
			return fmt.Errorf("%w: transaction-control statement %s is forbidden", ErrUnsupportedMigrationSQL, first)
		case "START":
			if second == "TRANSACTION" {
				return fmt.Errorf("%w: START TRANSACTION is forbidden", ErrUnsupportedMigrationSQL)
			}
		case "PREPARE":
			if second == "TRANSACTION" {
				return fmt.Errorf("%w: PREPARE TRANSACTION is forbidden", ErrUnsupportedMigrationSQL)
			}
		case "CREATE", "DROP":
			if first == "DROP" && second == "OWNED" {
				return fmt.Errorf("%w: DROP OWNED can remove the migration history table", ErrUnsupportedMigrationSQL)
			}
			if second == "DATABASE" || second == "TABLESPACE" || second == "SUBSCRIPTION" {
				return fmt.Errorf("%w: %s %s is forbidden inside a migration", ErrUnsupportedMigrationSQL, first, second)
			}
			if first == "CREATE" && second == "TEMP" {
				// CREATE TEMP is transactional and remains supported.
			}
			if second == "INDEX" || second == "UNIQUE" || second == "MATERIALIZED" {
				if containsToken(tokens[:minInt(len(tokens), 8)], "CONCURRENTLY") {
					return fmt.Errorf("%w: concurrent index/materialized-view operation is forbidden", ErrUnsupportedMigrationSQL)
				}
			}
		case "REASSIGN":
			if second == "OWNED" {
				return fmt.Errorf("%w: REASSIGN OWNED can change migration history ownership", ErrUnsupportedMigrationSQL)
			}
		case "REINDEX":
			if containsToken(tokens[:minInt(len(tokens), 8)], "CONCURRENTLY") {
				return fmt.Errorf("%w: REINDEX CONCURRENTLY is forbidden", ErrUnsupportedMigrationSQL)
			}
		case "REFRESH":
			if second == "MATERIALIZED" && third == "VIEW" && containsToken(tokens[:minInt(len(tokens), 5)], "CONCURRENTLY") {
				return fmt.Errorf("%w: REFRESH MATERIALIZED VIEW CONCURRENTLY is forbidden", ErrUnsupportedMigrationSQL)
			}
		case "VACUUM":
			return fmt.Errorf("%w: VACUUM is forbidden inside a migration", ErrUnsupportedMigrationSQL)
		case "ALTER":
			if second == "SYSTEM" {
				return fmt.Errorf("%w: ALTER SYSTEM is forbidden inside a migration", ErrUnsupportedMigrationSQL)
			}
			if second == "SUBSCRIPTION" && containsToken(tokens, "REFRESH") {
				return fmt.Errorf("%w: ALTER SUBSCRIPTION ... REFRESH is forbidden inside a migration", ErrUnsupportedMigrationSQL)
			}
		case "CHECKPOINT":
			return fmt.Errorf("%w: CHECKPOINT is forbidden inside a migration", ErrUnsupportedMigrationSQL)
		case "DISCARD":
			if second == "ALL" {
				return fmt.Errorf("%w: DISCARD ALL is forbidden inside a migration", ErrUnsupportedMigrationSQL)
			}
		case "SET":
			if second == "LOCAL" && third == "ROLE" {
				role := tokenAt(tokens, 3)
				if len(tokens) != 4 || !isAllowedMigrationOwnerRole(role) {
					return fmt.Errorf("%w: SET LOCAL ROLE target is not an approved migration owner role", ErrUnsupportedMigrationSQL)
				}
				break
			}
			if second == "ROLE" ||
				(second == "SESSION" && (third == "ROLE" || third == "AUTHORIZATION")) ||
				(second == "LOCAL" && third == "SESSION" && tokenAt(tokens, 3) == "AUTHORIZATION") {
				return fmt.Errorf("%w: changing the migration session identity is forbidden", ErrUnsupportedMigrationSQL)
			}
		case "RESET":
			if second == "ROLE" {
				if len(tokens) != 2 {
					return fmt.Errorf("%w: malformed RESET ROLE statement", ErrUnsupportedMigrationSQL)
				}
				break
			}
			if second == "SESSION" && third == "AUTHORIZATION" {
				return fmt.Errorf("%w: changing the migration session identity is forbidden", ErrUnsupportedMigrationSQL)
			}
		}
	}
	return nil
}

func tokenAt(tokens []string, index int) string {
	if index < 0 || index >= len(tokens) {
		return ""
	}
	return tokens[index]
}

func containsToken(tokens []string, target string) bool {
	for _, token := range tokens {
		if token == target {
			return true
		}
	}
	return false
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func topLevelSQLStatements(sql string) ([][]string, error) {
	var statements [][]string
	var tokens []string
	flushToken := func(token *strings.Builder) {
		if token.Len() > 0 {
			tokens = append(tokens, strings.ToUpper(token.String()))
			token.Reset()
		}
	}
	flushStatement := func() {
		if len(tokens) > 0 {
			statements = append(statements, tokens)
			tokens = nil
		}
	}

	var token strings.Builder
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			flushToken(&token)
			i += 2
			for i < len(sql) && sql[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			flushToken(&token)
			i += 2
			depth := 1
			for i < len(sql) && depth > 0 {
				if i+1 < len(sql) && sql[i] == '/' && sql[i+1] == '*' {
					depth++
					i += 2
				} else if i+1 < len(sql) && sql[i] == '*' && sql[i+1] == '/' {
					depth--
					i += 2
				} else {
					i++
				}
			}
			if depth != 0 {
				return nil, fmt.Errorf("unterminated block comment")
			}
		case c == '\'':
			escapeString := i > 0 && (sql[i-1] == 'e' || sql[i-1] == 'E') && strings.EqualFold(token.String(), "E")
			flushToken(&token)
			i++
			closed := false
			for i < len(sql) {
				if escapeString && sql[i] == '\\' && i+1 < len(sql) {
					i += 2
					continue
				}
				if sql[i] == '\'' {
					if i+1 < len(sql) && sql[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated string literal")
			}
		case c == '"':
			flushToken(&token)
			i++
			closed := false
			for i < len(sql) {
				if sql[i] == '"' {
					if i+1 < len(sql) && sql[i+1] == '"' {
						i += 2
						continue
					}
					i++
					closed = true
					break
				}
				i++
			}
			if !closed {
				return nil, fmt.Errorf("unterminated quoted identifier")
			}
		case c == '$':
			if delimiter, ok := dollarDelimiter(sql[i:]); ok {
				flushToken(&token)
				i += len(delimiter)
				end := strings.Index(sql[i:], delimiter)
				if end < 0 {
					return nil, fmt.Errorf("unterminated dollar-quoted string")
				}
				i += end + len(delimiter)
			} else {
				token.WriteByte(c)
				i++
			}
		case c == ';':
			flushToken(&token)
			flushStatement()
			i++
		case unicode.IsSpace(rune(c)) || strings.ContainsRune(",()=<>!+-*/.%[]{}", rune(c)):
			flushToken(&token)
			i++
		default:
			token.WriteByte(c)
			i++
		}
	}
	flushToken(&token)
	flushStatement()
	return statements, nil
}

func dollarDelimiter(input string) (string, bool) {
	if len(input) < 2 || input[0] != '$' {
		return "", false
	}
	for i := 1; i < len(input); i++ {
		if input[i] == '$' {
			return input[:i+1], true
		}
		c := rune(input[i])
		if !(unicode.IsLetter(c) || unicode.IsDigit(c) || c == '_') {
			return "", false
		}
	}
	return "", false
}

  
// isAllowedMigrationOwnerRole limits transaction-local role changes to the
// non-login, non-privileged owner roles provisioned for schema migrations.
// SET LOCAL ROLE is scoped to the current migration transaction; session_user
// remains tele_arch_migrator and PostgreSQL restores current_user at commit.
func isAllowedMigrationOwnerRole(role string) bool {
	switch role {
	case "AUTH_OWNER", "USER_OWNER", "LESSONS_OWNER", "PLATFORM_OWNER",
		"PLATFORM_CONTEXT_VERIFIER", "PLATFORM_AUDIT_WRITER":
		return true
	default:
		return false
	}
}
