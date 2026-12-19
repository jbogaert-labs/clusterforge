package dbsql

import "strings"

// SplitStatements deelt een script op in statements, op de puntkomma's die
// niet in een string, een naam tussen aanhalingstekens of commentaar
// staan. Bij PostgreSQL telt ook een string tussen dollars ($$ of $tag$),
// bij MariaDB een naam tussen backticks en # als commentaar. Een statement
// met alleen commentaar of witruimte valt weg. Terminated zegt dat er na de
// laatste puntkomma niets meer dan commentaar of witruimte staat.
//
// DELIMITER van de client van MariaDB kent het niet; een procedure met
// BEGIN ... END wordt dus opgedeeld zoals de client zonder DELIMITER dat
// ook doet.
func SplitStatements(sql, engine string) (stmts []string, terminated bool) {
	pg := engine == "postgresql"
	start := 0
	content := false // er staat iets anders dan commentaar sinds start
	n := len(sql)
	flush := func(end int) {
		if content {
			stmts = append(stmts, strings.TrimSpace(sql[start:end]))
		}
		start, content = end+1, false
	}
	for i := 0; i < n; i++ {
		c := sql[i]
		switch {
		case c == ';':
			flush(i)
			continue
		case c == '-' && i+1 < n && sql[i+1] == '-', !pg && c == '#':
			for i < n && sql[i] != '\n' {
				i++
			}
			continue
		case c == '/' && i+1 < n && sql[i+1] == '*':
			// PostgreSQL nest commentaar; MariaDB niet.
			depth := 1
			i += 2
			for i < n && depth > 0 {
				switch {
				case sql[i] == '*' && i+1 < n && sql[i+1] == '/':
					depth--
					i++
				case pg && sql[i] == '/' && i+1 < n && sql[i+1] == '*':
					depth++
					i++
				}
				i++
			}
			i--
			continue
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			continue
		}
		content = true
		switch {
		case c == '\'' || c == '"' || (!pg && c == '`'):
			// Bij PostgreSQL is een backslash alleen een escape in E'...'.
			backslash := !pg || (c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e'))
			i = skipQuoted(sql, i, c, backslash)
		case pg && c == '$':
			if tag, ok := dollarTag(sql, i); ok {
				if j := strings.Index(sql[i+len(tag):], tag); j >= 0 {
					i += len(tag) + j + len(tag) - 1
				} else {
					i = n
				}
			}
		}
	}
	terminated = !content
	if content {
		stmts = append(stmts, strings.TrimSpace(sql[start:]))
	}
	return stmts, terminated
}

// skipQuoted geeft de index van het aanhalingsteken dat de string vanaf i
// sluit; twee na elkaar is er één in de string.
func skipQuoted(sql string, i int, q byte, backslash bool) int {
	for i++; i < len(sql); i++ {
		switch {
		case backslash && sql[i] == '\\':
			i++
		case sql[i] == q && i+1 < len(sql) && sql[i+1] == q:
			i++
		case sql[i] == q:
			return i
		}
	}
	return len(sql)
}

// dollarTag leest $tag$ vanaf i; een $ gevolgd door een cijfer is een
// parameter zoals $1.
func dollarTag(sql string, i int) (string, bool) {
	for j := i + 1; j < len(sql); j++ {
		c := sql[j]
		switch {
		case c == '$':
			return sql[i : j+1], true
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || (j > i+1 && c >= '0' && c <= '9'):
		default:
			return "", false
		}
	}
	return "", false
}
