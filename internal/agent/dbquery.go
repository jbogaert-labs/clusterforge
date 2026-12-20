package agent

// Een eigen query van Databasebeheer (protocol.DBQuery): de enige SQL die
// de agent uitvoert zonder dat ze uit dbsql komt. De query gaat via stdin
// naar mariadb of psql, nooit als argument. Zonder Write is de sessie
// alleen-lezen. Het antwoord is het laatste statement dat rijen gaf, met
// een grens op rijen en bytes, zodat het in één bericht naar de server past.

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/agent/dbsql"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// queryStdoutMax is hoeveel uitvoer van mariadb of psql de agent leest;
// de rest gooit hij weg (het antwoord heeft toch een grens).
const queryStdoutMax = 32 << 20

// pgNull staat in de uitvoer van psql voor NULL, zodat het verschilt van
// een lege string.
const pgNull = "\x1ecf-null\x1e"

// mariaAffected is de kolom die de agent na de query van MariaDB vraagt.
const mariaAffected = "cf_affected"

// queryDatabase is een naam die als argument naar mariadb of psql mag: geen
// optie, en geen verbindingsstring van psql (met =).
var queryDatabase = regexp.MustCompile(`^[A-Za-z0-9_$][A-Za-z0-9_$\-]{0,62}$`)

// pgTag is de regel waarmee psql een opdracht zonder rijen meldt.
var pgTag = regexp.MustCompile(`^[A-Z][A-Z ]*[A-Z]( [0-9]+){0,2}$`)

func queryErr(msg string) protocol.DBResponse {
	return protocol.DBResponse{Error: msg, Servers: []protocol.DBServer{}}
}

func (a *Agent) dbQuery(ctx context.Context, engine string, req *protocol.DBQueryRequest) protocol.DBResponse {
	switch {
	case req == nil || strings.TrimSpace(req.SQL) == "":
		return queryErr("geen query")
	case len(req.SQL) > protocol.DBQueryMaxSQL:
		return queryErr(fmt.Sprintf("de query is langer dan %d KiB", protocol.DBQueryMaxSQL>>10))
	case strings.ContainsRune(req.SQL, 0):
		return queryErr("de query bevat een NUL-teken")
	case req.Database != "" && !queryDatabase.MatchString(req.Database):
		return queryErr("ongeldige databasenaam " + strconv.Quote(req.Database))
	}
	if err := dbsql.CheckConsole(req.SQL, engine, req.Write); err != nil {
		return queryErr(err.Error())
	}
	limits := queryLimits{rows: req.MaxRows}
	if limits.rows <= 0 {
		limits.rows = protocol.DBQueryDefaultRows
	}
	limits.rows = min(limits.rows, protocol.DBQueryMaxRows)
	start := time.Now()
	var res *protocol.DBQueryResult
	var err error
	if engine == protocol.DBPostgreSQL {
		if err := a.needPG(ctx); err != nil {
			return queryErr(err.Error())
		}
		res, err = a.pgQuery(ctx, req, limits)
	} else {
		if err := a.needMaria(ctx); err != nil {
			return queryErr(err.Error())
		}
		res, err = a.mariaRun(ctx, req, limits)
	}
	if err != nil {
		return queryErr(err.Error())
	}
	res.DurationMS = time.Since(start).Milliseconds()
	return protocol.DBResponse{Servers: []protocol.DBServer{}, Query: res}
}

type queryLimits struct{ rows int }

// mariaScript is de query met ervoor de instellingen van de sessie, op
// dezelfde regel zodat de regelnummers in een fout kloppen, en erna het
// aantal geraakte rijen.
func mariaScript(req *protocol.DBQueryRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "SET SESSION max_statement_time=%d; ", int(protocol.DBQueryReadTimeout/time.Second))
	if !req.Write {
		b.WriteString("SET SESSION TRANSACTION READ ONLY; ")
	}
	sql := strings.TrimRight(req.SQL, " \t\r\n")
	b.WriteString(sql)
	if _, terminated := dbsql.SplitStatements(sql, protocol.DBMariaDB); !terminated {
		b.WriteString(";")
	}
	b.WriteString("\nSELECT ROW_COUNT() AS " + mariaAffected + ";\n")
	return b.String()
}

func (a *Agent) mariaRun(ctx context.Context, req *protocol.DBQueryRequest, lim queryLimits) (*protocol.DBQueryResult, error) {
	// --binary-mode: de client voert geen eigen opdrachten (\!, system)
	// uit; CheckConsole weigert die al, dit is de tweede grens.
	args := []string{"--xml", "--binary-mode", "--skip-print-query-on-error", "--default-character-set=utf8mb4"}
	if req.Database != "" {
		args = append(args, "--database="+req.Database)
	}
	script := mariaScript(req)
	stdout, stderr, err := a.runQuery(ctx, []byte(script), "mariadb", args...)
	if err != nil && notInstalled(err) {
		stdout, stderr, err = a.runQuery(ctx, []byte(script), "mysql", args...)
	}
	if err != nil {
		return nil, errors.New(mariaQueryError(stderr, err))
	}
	return parseMariaXML(stdout, lim)
}

// mariaQueryError is de regel met ERROR van de client.
func mariaQueryError(stderr string, err error) string {
	for line := range strings.SplitSeq(stderr, "\n") {
		if strings.HasPrefix(line, "ERROR") {
			return clip(strings.TrimSpace(line), 1000)
		}
	}
	if s := strings.TrimSpace(stderr); s != "" {
		return clip(firstLine(s), 1000)
	}
	return err.Error()
}

// resultSet is één resultaat in de uitvoer.
type resultSet struct {
	columns   []string
	rows      [][]*string
	bytes     int
	truncated bool
}

func (r *resultSet) add(row []*string, lim queryLimits) {
	if r.truncated || len(r.rows) >= lim.rows {
		r.truncated = true
		return
	}
	size := 0
	for i, v := range row {
		if v == nil {
			continue
		}
		if len(*v) > protocol.DBQueryMaxCell {
			s := clipUTF8(*v, protocol.DBQueryMaxCell) + "…"
			row[i] = &s
		}
		size += len(*row[i])
	}
	if r.bytes+size > protocol.DBQueryMaxBytes && len(r.rows) > 0 {
		r.truncated = true
		return
	}
	r.bytes += size
	r.rows = append(r.rows, row)
}

// clipUTF8 kapt s af op hoogstens n bytes, niet midden in een teken.
func clipUTF8(s string, n int) string {
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

// parseMariaXML leest de uitvoer van mariadb --xml: een <resultset> per
// statement met rijen, met <field name="..." xsi:nil="true"/> voor NULL.
// Het laatste is het aantal geraakte rijen (mariaScript).
func parseMariaXML(out []byte, lim queryLimits) (*protocol.DBQueryResult, error) {
	dec := xml.NewDecoder(bytes.NewReader(out))
	dec.Strict = false
	var sets []*resultSet
	var cur *resultSet
	var row []*string
	var names []string
	var field *strings.Builder
	var null bool
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			// Afgekapte uitvoer: neem wat er is.
			if cur != nil {
				cur.truncated = true
			}
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "resultset":
				cur = &resultSet{}
				sets = append(sets, cur)
			case "row":
				row, names = nil, nil
			case "field":
				field, null = &strings.Builder{}, false
				name := ""
				for _, at := range t.Attr {
					switch at.Name.Local {
					case "name":
						name = at.Value
					case "nil":
						null = at.Value == "true"
					}
				}
				names = append(names, name)
			}
		case xml.CharData:
			if field != nil {
				field.Write(t)
			}
		case xml.EndElement:
			switch t.Name.Local {
			case "field":
				if field == nil {
					continue
				}
				if null {
					row = append(row, nil)
				} else {
					s := field.String()
					row = append(row, &s)
				}
				field = nil
			case "row":
				if cur == nil {
					continue
				}
				if cur.columns == nil {
					cur.columns = names
				}
				cur.add(row, lim)
			}
		}
	}
	res := &protocol.DBQueryResult{Columns: []string{}, Rows: [][]*string{}, Affected: -1}
	if n := len(sets); n > 0 && len(sets[n-1].columns) == 1 && sets[n-1].columns[0] == mariaAffected {
		if last := sets[n-1]; len(last.rows) == 1 && last.rows[0][0] != nil {
			res.Affected, _ = strconv.ParseInt(*last.rows[0][0], 10, 64)
		}
		sets = sets[:n-1]
	}
	if n := len(sets); n > 0 {
		last := sets[n-1]
		res.Columns = nonNilStrings(last.columns)
		res.Rows = last.rows
		res.Truncated = last.truncated
		if res.Rows == nil {
			res.Rows = [][]*string{}
		}
	}
	return res, nil
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// pgArgsFor is psql als postgres via de socket, met CSV-uitvoer, NULL als
// pgNull en alleen het resultaat van het laatste statement. PGOPTIONS zet
// de sessie: alleen-lezen zonder Write, de tijdslimiet per statement, en
// geen NOTICE of WARNING tussen de uitvoer.
func pgArgsFor(req *protocol.DBQueryRequest) []string {
	opts := fmt.Sprintf("-c statement_timeout=%d -c client_min_messages=error", protocol.DBQueryReadTimeout.Milliseconds())
	if !req.Write {
		opts += " -c default_transaction_read_only=on"
	}
	db := req.Database
	if db == "" {
		db = "postgres"
	}
	return []string{"-u", "postgres", "--", "env", "PGOPTIONS=" + opts, "psql", "-X", "--csv", "-P", "null=" + pgNull, "-P", "pager=off",
		"-v", "ON_ERROR_STOP=1", "-v", "SHOW_ALL_RESULTS=off", "-d", db}
}

// pgScript zet de statements achter elkaar met \; zodat psql ze als één
// verzoek stuurt (één transactie) en alleen het laatste resultaat toont.
func pgScript(sql string) string {
	stmts, _ := dbsql.SplitStatements(sql, protocol.DBPostgreSQL)
	return strings.Join(stmts, " \\;\n") + ";\n"
}

func (a *Agent) pgQuery(ctx context.Context, req *protocol.DBQueryRequest, lim queryLimits) (*protocol.DBQueryResult, error) {
	if stmts, _ := dbsql.SplitStatements(req.SQL, protocol.DBPostgreSQL); len(stmts) == 0 {
		return nil, errors.New("de query bevat alleen commentaar")
	}
	stdout, stderr, err := a.runQuery(ctx, []byte(pgScript(req.SQL)), "runuser", pgArgsFor(req)...)
	if err != nil {
		return nil, errors.New(pgError([]byte(stderr), err, ""))
	}
	return parsePGCSV(stdout, lim)
}

// parsePGCSV leest de uitvoer van psql --csv: een kopregel en de rijen, of
// één regel met de opdracht zoals UPDATE 3.
func parsePGCSV(out []byte, lim queryLimits) (*protocol.DBQueryResult, error) {
	res := &protocol.DBQueryResult{Columns: []string{}, Rows: [][]*string{}, Affected: -1}
	text := strings.TrimRight(string(out), "\n")
	if text == "" {
		return res, nil
	}
	if !strings.Contains(text, "\n") && pgTag.MatchString(text) {
		res.Tag = text
		f := strings.Fields(text)
		if n, err := strconv.ParseInt(f[len(f)-1], 10, 64); err == nil && len(f) > 1 {
			res.Affected = n
		}
		return res, nil
	}
	r := csv.NewReader(strings.NewReader(text))
	r.FieldsPerRecord = -1
	r.LazyQuotes = true
	header, err := r.Read()
	if err != nil {
		return nil, fmt.Errorf("uitvoer van psql niet te lezen: %w", err)
	}
	res.Columns = header
	set := resultSet{}
	for {
		rec, err := r.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			set.truncated = true
			break
		}
		row := make([]*string, len(rec))
		for i, v := range rec {
			if v != pgNull {
				row[i] = &v
			}
		}
		set.add(row, lim)
	}
	res.Rows, res.Truncated = set.rows, set.truncated
	if res.Rows == nil {
		res.Rows = [][]*string{}
	}
	return res, nil
}

// runQuery voert een programma uit met stdin als invoer, en geeft stdout
// (hoogstens queryStdoutMax) en stderr apart. Een vervangen ExecStdin geeft
// stdout en stderr samen; dat is dan beide.
func (a *Agent) runQuery(ctx context.Context, stdin []byte, name string, args ...string) ([]byte, string, error) {
	if a.ExecStdin != nil {
		out, err := a.ExecStdin(ctx, stdin, name, args...)
		return out, string(out), err
	}
	if a.Exec != nil {
		return nil, "", errors.New("agent: Exec zonder ExecStdin")
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, "", err
	}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	cmd.Dir = "/"
	cmd.Stdin = bytes.NewReader(stdin)
	stdout := &cappedBuffer{max: queryStdoutMax}
	var stderr bytes.Buffer
	cmd.Stdout = stdout
	cmd.Stderr = &capWriter{w: &stderr, max: 64 << 10}
	err = cmd.Run()
	if ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return stdout.Bytes(), stderr.String(), err
}

// cappedBuffer bewaart hoogstens max bytes en gooit de rest weg, zonder
// het programma te laten falen.
type cappedBuffer struct {
	bytes.Buffer
	max int
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		b.Buffer.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

type capWriter struct {
	w   io.Writer
	max int
	n   int
}

func (c *capWriter) Write(p []byte) (int, error) {
	if room := c.max - c.n; room > 0 {
		k := min(room, len(p))
		_, _ = c.w.Write(p[:k])
		c.n += k
	}
	return len(p), nil
}
