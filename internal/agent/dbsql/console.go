package dbsql

import (
	"fmt"
	"regexp"
	"strings"
)

// CheckConsole controleert een eigen query van Databasebeheer voordat ze
// naar mariadb of psql gaat. De server doet dat bij het starten en de
// agent nog eens voor hij de query uitvoert.
//
// Altijd geweigerd: opdrachten van de client zelf. psql voert \! en \copy
// ... program uit als shellopdracht, mariadb kent \! en system; dat zijn
// geen SQL en ze horen niet in een SQL-console.
//
// Zonder write: alleen statements die lezen (SELECT, WITH, SHOW, EXPLAIN,
// ...), geen COPY of INTO OUTFILE (schrijft een bestand op de node, ook
// in een alleen-lezen transactie) en geen functies die de server of
// bestanden veranderen. De alleen-lezen sessie blijft de echte grens; dit
// voorkomt dat een leesquery die grens omzeilt en zonder vermelding in het
// logboek toch iets verandert.
func CheckConsole(sql, engine string, write bool) error {
	pg := engine == "postgresql"
	code := blankLiterals(sql, pg)
	if i := strings.IndexByte(code, '\\'); i >= 0 {
		return fmt.Errorf("opdrachten van de client (zoals %s) kunnen niet in Databasebeheer; schrijf gewone SQL", clientCommand(sql[i:]))
	}
	if !pg {
		// De client leest een lange opdracht als eerste woord van een
		// regel waarvoor het vorige statement af is.
		for stmt := range strings.SplitSeq(code, ";") {
			if w := strings.ToLower(firstWord(stmt)); mariaClientCommands[w] {
				return fmt.Errorf("opdrachten van de client (zoals %s) kunnen niet in Databasebeheer; schrijf gewone SQL", w)
			}
		}
	}
	if write {
		return nil
	}
	allowed, forbidden := mariaReadStatements, mariaForbidden
	if pg {
		allowed, forbidden = pgReadStatements, pgForbidden
	}
	for stmt := range strings.SplitSeq(code, ";") {
		w := strings.ToUpper(firstWord(strings.TrimLeft(strings.TrimSpace(stmt), "(")))
		switch {
		case w == "":
			continue
		case w == "SET" && readOnlySet(stmt, pg):
		case !allowed[w]:
			return fmt.Errorf("%s verandert iets; zonder Schrijven kan alleen een leesquery (SELECT, SHOW, EXPLAIN, ...)", w)
		}
		if m := forbidden.FindString(stmt); m != "" {
			return fmt.Errorf("%s kan niet zonder Schrijven: het verandert de server of bestanden op de node", strings.ToUpper(strings.Join(strings.Fields(m), " ")))
		}
	}
	return nil
}

var (
	pgReadStatements    = map[string]bool{"SELECT": true, "WITH": true, "SHOW": true, "EXPLAIN": true, "VALUES": true, "TABLE": true}
	mariaReadStatements = map[string]bool{"SELECT": true, "WITH": true, "SHOW": true, "EXPLAIN": true, "DESCRIBE": true, "DESC": true,
		"VALUES": true, "TABLE": true, "USE": true, "HELP": true}

	// pgForbidden zijn functies die buiten de transactie iets doen: een
	// bestand schrijven of lezen als postgres, een andere verbinding, de
	// instellingen of de replicatie.
	pgForbidden = regexp.MustCompile(`(?i)\b(lo_export|lo_import|lo_unlink|lo_put|lo_from_bytea|pg_file_write|pg_file_rename|pg_file_unlink|pg_file_sync|` +
		`dblink\w*|set_config|pg_terminate_backend|pg_cancel_backend|pg_reload_conf|pg_rotate_logfile|pg_promote|pg_switch_wal|` +
		`pg_create_restore_point|pg_\w*replication_slot\w*|pg_replication_origin_\w+|pg_stat_reset\w*|pg_wal_replay_\w+|pg_backup_\w+|` +
		`pg_log_backend_memory_contexts|pg_advisory\w*lock\w*|nextval|setval)\s*\(`)
	mariaForbidden = regexp.MustCompile(`(?i)\binto\s+(outfile|dumpfile)\b|\bfor\s+update\b|\block\s+in\s+share\s+mode\b|\b(get_lock|release_lock|release_all_locks|sys_exec|sys_eval)\s*\(`)

	// mariaClientCommands zijn de lange opdrachten van de client van
	// MariaDB die aan het begin van een regel gelden.
	mariaClientCommands = map[string]bool{"system": true, "source": true, "tee": true, "notee": true, "pager": true, "nopager": true,
		"edit": true, "connect": true, "delimiter": true, "charset": true, "prompt": true, "rehash": true, "ego": true, "go": true,
		"exit": true, "quit": true}

	pgSafeSet    = regexp.MustCompile(`(?i)^\s*set\s+(session\s+|local\s+)?(search_path|timezone|time\s+zone|datestyle|intervalstyle|extra_float_digits|bytea_output|client_encoding|lc_messages|lc_monetary|lc_numeric|lc_time|work_mem|enable_\w+|jit\w*|random_page_cost|seq_page_cost|cpu_\w+_cost)\b`)
	mariaSafeSet = regexp.MustCompile(`(?i)^\s*set\s+(@[\w.$]+\s*:?=|names\b|character\s+set\b|(session\s+|@@session\.|@@)?(time_zone|sql_mode|group_concat_max_len|max_recursive_iterations|optimizer_\w+|div_precision_increment|lc_time_names|sql_select_limit|max_join_size|sql_big_selects)\b)`)
)

// readOnlySet zegt of een SET zonder Schrijven mag: alleen instellingen
// van de sessie die niets aan de gegevens veranderen.
func readOnlySet(stmt string, pg bool) bool {
	if pg {
		return pgSafeSet.MatchString(stmt)
	}
	return mariaSafeSet.MatchString(stmt)
}

func firstWord(s string) string {
	s = strings.TrimSpace(s)
	end := strings.IndexFunc(s, func(r rune) bool {
		return !(r == '_' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9')
	})
	if end < 0 {
		return s
	}
	return s[:end]
}

// clientCommand is het begin van een opdracht van de client, voor de fout.
func clientCommand(s string) string {
	end := strings.IndexAny(s, " \t\r\n;")
	if end < 0 || end > 12 {
		end = min(len(s), 12)
	}
	return s[:end]
}

// blankLiterals vervangt strings, namen tussen aanhalingstekens en
// commentaar door spaties (de regeleinden blijven), zodat wat overblijft
// alleen de code zelf is: een \ of ; daarin is echt van de query.
func blankLiterals(sql string, pg bool) string {
	b := []byte(sql)
	blank := func(from, to int) {
		for k := from; k < to && k < len(b); k++ {
			if b[k] != '\n' {
				b[k] = ' '
			}
		}
	}
	n := len(sql)
	for i := 0; i < n; i++ {
		c := sql[i]
		switch {
		case c == '-' && i+1 < n && sql[i+1] == '-', !pg && c == '#':
			j := i
			for j < n && sql[j] != '\n' {
				j++
			}
			blank(i, j)
			i = j - 1
		case c == '/' && i+1 < n && sql[i+1] == '*':
			depth, j := 1, i+2
			for j < n && depth > 0 {
				switch {
				case sql[j] == '*' && j+1 < n && sql[j+1] == '/':
					depth--
					j++
				case pg && sql[j] == '/' && j+1 < n && sql[j+1] == '*':
					depth++
					j++
				}
				j++
			}
			// MariaDB voert /*! ... */ en /*M! ... */ wel uit: die blijven staan.
			if !pg && i+2 < n && (sql[i+2] == '!' || sql[i+2] == 'M' && i+3 < n && sql[i+3] == '!') {
				k := strings.IndexByte(sql[i:], '!') + i + 1
				for k < n && sql[k] >= '0' && sql[k] <= '9' { // /*!50001 ...
					k++
				}
				blank(i, k)
				blank(j-2, j)
			} else {
				blank(i, j)
			}
			i = j - 1
		case c == '\'' || c == '"' || (!pg && c == '`'):
			backslash := !pg || (c == '\'' && i > 0 && (sql[i-1] == 'E' || sql[i-1] == 'e'))
			j := skipQuoted(sql, i, c, backslash)
			blank(i, j+1)
			i = j
		case pg && c == '$':
			if tag, ok := dollarTag(sql, i); ok {
				end := n
				if j := strings.Index(sql[i+len(tag):], tag); j >= 0 {
					end = i + len(tag) + j + len(tag)
				}
				blank(i, end)
				i = end - 1
			}
		}
	}
	return string(b)
}
