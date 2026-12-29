package catalog

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tokenKind uint8

const (
	tokenWord tokenKind = iota
	tokenQuotedIdentifier
	tokenLiteral
	tokenSymbol
	tokenSemicolon
)

type sqlToken struct {
	kind tokenKind
	text string
}

// lexSQL removes comments and literal contents from the command stream while
// preserving statement boundaries. It is intentionally lexical, not a SQL parser.
func lexSQL(sql string) ([]sqlToken, error) {
	tokens := make([]sqlToken, 0, 32)
	for i := 0; i < len(sql); {
		c := sql[i]
		if isSQLSpace(c) {
			i++
			continue
		}

		if c == '-' && i+1 < len(sql) && sql[i+1] == '-' {
			i += 2
			for i < len(sql) && sql[i] != '\n' && sql[i] != '\r' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < len(sql) && sql[i+1] == '*' {
			start := i
			i += 2
			depth := 1
			for i < len(sql) && depth > 0 {
				switch {
				case i+1 < len(sql) && sql[i] == '/' && sql[i+1] == '*':
					depth++
					i += 2
				case i+1 < len(sql) && sql[i] == '*' && sql[i+1] == '/':
					depth--
					i += 2
				default:
					i++
				}
			}
			if depth != 0 {
				return nil, fmt.Errorf("unterminated block comment at byte %d", start)
			}
			continue
		}

		// PostgreSQL escape, bit, hex, and national strings can have a
		// one-character prefix directly adjacent to the opening quote.
		if isStringPrefixAt(sql, i) {
			prefix := sql[i]
			escape := prefix == 'e' || prefix == 'E'
			end, err := scanSingleQuoted(sql, i+1, escape)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, sqlToken{kind: tokenLiteral})
			i = end
			continue
		}

		switch c {
		case '\'':
			end, err := scanSingleQuoted(sql, i, false)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, sqlToken{kind: tokenLiteral})
			i = end
			continue
		case '"':
			end, identifier, err := scanDoubleQuoted(sql, i)
			if err != nil {
				return nil, err
			}
			tokens = append(tokens, sqlToken{kind: tokenQuotedIdentifier, text: identifier})
			i = end
			continue
		case '$':
			if delimiter, ok := dollarQuoteDelimiter(sql, i); ok {
				contentStart := i + len(delimiter)
				closeOffset := strings.Index(sql[contentStart:], delimiter)
				if closeOffset < 0 {
					return nil, fmt.Errorf("unterminated dollar-quoted string %q at byte %d", delimiter, i)
				}
				i = contentStart + closeOffset + len(delimiter)
				tokens = append(tokens, sqlToken{kind: tokenLiteral})
				continue
			}
		case ';':
			tokens = append(tokens, sqlToken{kind: tokenSemicolon, text: ";"})
			i++
			continue
		}

		if isIdentifierStartAt(sql, i) {
			start := i
			_, size := utf8.DecodeRuneInString(sql[i:])
			i += size
			for i < len(sql) && isIdentifierContinueAt(sql, i) {
				_, size = utf8.DecodeRuneInString(sql[i:])
				i += size
			}
			word := strings.ToLower(sql[start:i])
			tokens = append(tokens, sqlToken{kind: tokenWord, text: word})
			continue
		}

		// Keep punctuation as a token so statements remain non-empty. Only an
		// unquoted word token can ever match a forbidden SQL keyword.
		tokens = append(tokens, sqlToken{kind: tokenSymbol, text: string(c)})
		i++
	}
	return tokens, nil
}

func isSQLSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isStringPrefixAt(sql string, i int) bool {
	if i+1 >= len(sql) || sql[i+1] != '\'' {
		return false
	}
	if i > 0 && isASCIIIdentifierContinue(sql[i-1]) {
		return false
	}
	switch sql[i] {
	case 'e', 'E', 'b', 'B', 'x', 'X', 'n', 'N':
		return true
	default:
		return false
	}
}

func isASCIIIdentifierContinue(c byte) bool {
	return c == '_' || c == '$' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func scanSingleQuoted(sql string, quote int, escape bool) (int, error) {
	for i := quote + 1; i < len(sql); {
		switch sql[i] {
		case '\'':
			if i+1 < len(sql) && sql[i+1] == '\'' {
				i += 2
				continue
			}
			return i + 1, nil
		case '\\':
			if escape {
				if i+1 >= len(sql) {
					return 0, fmt.Errorf("unterminated escape string at byte %d", quote)
				}
				i += 2
				continue
			}
		}
		i++
	}
	return 0, fmt.Errorf("unterminated string literal at byte %d", quote)
}

func scanDoubleQuoted(sql string, quote int) (int, string, error) {
	var value strings.Builder
	for i := quote + 1; i < len(sql); {
		if sql[i] == '"' {
			if i+1 < len(sql) && sql[i+1] == '"' {
				value.WriteByte('"')
				i += 2
				continue
			}
			return i + 1, value.String(), nil
		}
		value.WriteByte(sql[i])
		i++
	}
	return 0, "", fmt.Errorf("unterminated quoted identifier at byte %d", quote)
}

func dollarQuoteDelimiter(sql string, start int) (string, bool) {
	if start+1 >= len(sql) {
		return "", false
	}
	if sql[start+1] == '$' {
		return "$$", true
	}
	if !isDollarTagStart(sql[start+1]) {
		return "", false
	}
	for i := start + 2; i < len(sql); i++ {
		if sql[i] == '$' {
			return sql[start : i+1], true
		}
		if !isDollarTagContinue(sql[i]) {
			return "", false
		}
	}
	return "", false
}

func isDollarTagStart(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func isDollarTagContinue(c byte) bool {
	return isDollarTagStart(c) || c >= '0' && c <= '9'
}

func isIdentifierStartAt(sql string, i int) bool {
	r, _ := utf8.DecodeRuneInString(sql[i:])
	return r == '_' || unicode.IsLetter(r)
}

func isIdentifierContinueAt(sql string, i int) bool {
	r, _ := utf8.DecodeRuneInString(sql[i:])
	return r == '_' || r == '$' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

func forbiddenSetStatement(statement []sqlToken) bool {
	word := func(index int, expected string) bool {
		return index < len(statement) && statement[index].kind == tokenWord && statement[index].text == expected
	}
	return word(1, "role") ||
		(word(1, "session") && (word(2, "role") || word(2, "authorization"))) ||
		(word(1, "local") && word(2, "session") && word(3, "authorization"))
}

func findNonTransactionalStatement(tokens []sqlToken) string {
	start := 0
	for end := 0; end <= len(tokens); end++ {
		if end != len(tokens) && tokens[end].kind != tokenSemicolon {
			continue
		}
		if reason := forbiddenStatement(tokens[start:end]); reason != "" {
			return reason
		}
		start = end + 1
	}
	return ""
}

func forbiddenStatement(statement []sqlToken) string {
	if len(statement) == 0 {
		return ""
	}
	word := func(index int, expected string) bool {
		return index < len(statement) && statement[index].kind == tokenWord && statement[index].text == expected
	}

	switch {
	case word(0, "begin"), word(0, "commit"), word(0, "end"), word(0, "rollback"), word(0, "abort"), word(0, "savepoint"), word(0, "release"), word(0, "start"):
		return statement[0].text
	case word(0, "vacuum"):
		return "VACUUM"
	case word(0, "alter") && word(1, "system"):
		return "ALTER SYSTEM"
	case word(0, "create"):
		if word(1, "database") {
			return "CREATE DATABASE"
		}
		if word(1, "tablespace") {
			return "CREATE TABLESPACE"
		}
		if word(1, "subscription") {
			return "CREATE SUBSCRIPTION"
		}
		index := 1
		if word(index, "unique") {
			index++
		}
		if word(index, "nulls") {
			index++
			if word(index, "not") {
				index++
			}
			if word(index, "distinct") {
				index++
			}
		}
		if word(index, "index") && word(index+1, "concurrently") {
			return "CREATE INDEX CONCURRENTLY"
		}
	case word(0, "drop"):
		if word(1, "database") {
			return "DROP DATABASE"
		}
		if word(1, "tablespace") {
			return "DROP TABLESPACE"
		}
		if word(1, "subscription") {
			return "DROP SUBSCRIPTION"
		}
		if word(1, "owned") {
			return "DROP OWNED"
		}
		if word(1, "index") && word(2, "concurrently") {
			return "DROP INDEX CONCURRENTLY"
		}
	case word(0, "reindex"):
		if word(1, "concurrently") {
			return "REINDEX CONCURRENTLY"
		}
		// PostgreSQL places CONCURRENTLY after the reindex object kind. An
		// optional parenthesized options clause may precede that kind.
		kind := 1
		if kind < len(statement) && statement[kind].kind == tokenSymbol && statement[kind].text == "(" {
			depth := 0
			for kind < len(statement) {
				if word(kind, "concurrently") {
					return "REINDEX CONCURRENTLY"
				}
				if statement[kind].kind == tokenSymbol && statement[kind].text == "(" {
					depth++
				} else if statement[kind].kind == tokenSymbol && statement[kind].text == ")" {
					depth--
					if depth == 0 {
						kind++
						break
					}
				}
				kind++
			}
		}
		if (word(kind, "index") || word(kind, "table") || word(kind, "schema") || word(kind, "database") || word(kind, "system")) && word(kind+1, "concurrently") {
			return "REINDEX CONCURRENTLY"
		}
	case word(0, "prepare") && word(1, "transaction"):
		return "PREPARE TRANSACTION"
	case word(0, "reassign") && word(1, "owned"):
		return "REASSIGN OWNED"
	case word(0, "checkpoint"):
		return "CHECKPOINT"
	case word(0, "discard") && word(1, "all"):
		return "DISCARD ALL"
	case word(0, "set") && forbiddenSetStatement(statement):
		return "SET ROLE/SESSION AUTHORIZATION"
	case word(0, "reset") && word(1, "session") && word(2, "authorization"):
		return "RESET SESSION AUTHORIZATION"
	case word(0, "alter") && word(1, "subscription"):
		for _, token := range statement {
			if token.kind == tokenWord && token.text == "refresh" {
				return "ALTER SUBSCRIPTION REFRESH"
			}
		}
	case word(0, "refresh") && word(1, "materialized") && word(2, "view") && word(3, "concurrently"):
		return "REFRESH MATERIALIZED VIEW CONCURRENTLY"
	}
	return ""
}
