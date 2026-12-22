package monitor

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/pkg/protocol"
)

// Monitoring scripts (custom items). An administrator writes a script in
// ClusterForge, approves it, and puts the item cf.script[<name>,<args>]
// of type agent in a template; the agent of each node runs it on the
// item's interval and the output is the value. JSON output feeds several
// values through dependent items with JSONPath preprocessing. Changing the
// content takes the approval away, and the agent checks the approved
// SHA-256 before it runs anything.

const (
	EventScriptSaved    = "monitor.script_saved"
	EventScriptApproved = "monitor.script_approved"
	EventScriptDeleted  = "monitor.script_deleted"
)

var scriptName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// Script is a monitoring script.
type Script struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Interpreter string     `json:"interpreter"`
	Content     string     `json:"content"`
	SHA256      string     `json:"sha256"`
	Timeout     int        `json:"timeout"`
	Privileged  bool       `json:"privileged"`
	Approved    bool       `json:"approved"`
	ApprovedBy  string     `json:"approved_by"`
	ApprovedAt  *time.Time `json:"approved_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// ScriptInput is a new or changed script.
type ScriptInput struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Interpreter string `json:"interpreter"`
	Content     string `json:"content"`
	Timeout     int    `json:"timeout"`
	Privileged  bool   `json:"privileged"`
}

func (in *ScriptInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Content = strings.ReplaceAll(in.Content, "\r\n", "\n")
	if !scriptName.MatchString(in.Name) {
		return invalid("naam: letters, cijfers, punt, streep en underscore, hoogstens 64 tekens")
	}
	if !slices.Contains(protocol.ScriptInterpreters, in.Interpreter) {
		return invalid("interpreter: sh, bash, python3, node of powershell")
	}
	if strings.TrimSpace(in.Content) == "" {
		return invalid("het script is leeg")
	}
	if len(in.Content) > protocol.MaxScriptBytes {
		return invalid("het script is groter dan 256 KiB")
	}
	if in.Timeout == 0 {
		in.Timeout = 10
	}
	if in.Timeout < 1 || in.Timeout > protocol.MaxScriptTimeout {
		return invalid("time-out tussen 1 en 60 seconden")
	}
	return nil
}

func scriptHash(content string) string {
	sum := sha256.Sum256([]byte(content))
	return hex.EncodeToString(sum[:])
}

const scriptCols = `id, name, description, interpreter, content, sha256, timeout_seconds, privileged,
	approved_sha256, approved_by, approved_at, created_at, updated_at`

type rowScanner interface{ Scan(dest ...any) error }

func scanScript(row rowScanner) (Script, error) {
	var x Script
	var approved string
	err := row.Scan(&x.ID, &x.Name, &x.Description, &x.Interpreter, &x.Content, &x.SHA256, &x.Timeout, &x.Privileged,
		&approved, &x.ApprovedBy, &x.ApprovedAt, &x.CreatedAt, &x.UpdatedAt)
	x.Approved = approved != "" && approved == x.SHA256
	if !x.Approved {
		x.ApprovedBy, x.ApprovedAt = "", nil
	}
	return x, err
}

// Scripts lists the monitoring scripts by name.
func (s *Service) Scripts(ctx context.Context) ([]Script, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+scriptCols+` FROM mon_scripts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Script{}
	for rows.Next() {
		x, err := scanScript(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Service) script(ctx context.Context, id uuid.UUID) (Script, error) {
	x, err := scanScript(s.pool.QueryRow(ctx, `SELECT `+scriptCols+` FROM mon_scripts WHERE id = $1`, id))
	return x, dbErr(err)
}

// scriptByName gives a script for the item cf.script[<name>].
func (s *Service) scriptByName(ctx context.Context, name string) (Script, error) {
	x, err := scanScript(s.pool.QueryRow(ctx, `SELECT `+scriptCols+` FROM mon_scripts WHERE name = $1`, name))
	return x, dbErr(err)
}

// scriptSame is true in the UPDATE of SaveScript when what an approval
// covers stays the same. The row itself is compared, so an approval that
// comes in at the same moment never carries over to other content.
const scriptSame = `(sha256 = $6 AND interpreter = $4 AND privileged = $8)`

// SaveScript adds a script (id nil) or changes one. A change of content,
// interpreter or privilege takes the approval away.
func (s *Service) SaveScript(ctx context.Context, actor events.Actor, id *uuid.UUID, in ScriptInput) (Script, error) {
	if err := in.normalize(); err != nil {
		return Script{}, err
	}
	sum := scriptHash(in.Content)
	var newID uuid.UUID
	var err error
	if id == nil {
		err = s.pool.QueryRow(ctx, `INSERT INTO mon_scripts (name, description, interpreter, content, sha256, timeout_seconds, privileged)
			VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			in.Name, in.Description, in.Interpreter, in.Content, sum, in.Timeout, in.Privileged).Scan(&newID)
	} else {
		newID = *id
		var tag interface{ RowsAffected() int64 }
		tag, err = s.pool.Exec(ctx, `UPDATE mon_scripts SET name = $2, description = $3, interpreter = $4, content = $5, sha256 = $6,
			timeout_seconds = $7, privileged = $8, updated_at = now(),
			approved_sha256 = CASE WHEN `+scriptSame+` THEN approved_sha256 ELSE '' END,
			approved_by = CASE WHEN `+scriptSame+` THEN approved_by ELSE '' END,
			approved_at = CASE WHEN `+scriptSame+` THEN approved_at ELSE NULL END
			WHERE id = $1`, newID, in.Name, in.Description, in.Interpreter, in.Content, sum, in.Timeout, in.Privileged)
		if err == nil && tag.RowsAffected() == 0 {
			err = ErrNotFound
		}
	}
	if err != nil {
		return Script{}, dbErr(err)
	}
	s.audit(ctx, actor, "mon_script", newID, EventScriptSaved, map[string]any{"name": in.Name, "sha256": sum, "new": id == nil})
	return s.script(ctx, newID)
}

// ScriptApproval is what the administrator saw when approving a script.
type ScriptApproval struct {
	SHA256      string `json:"sha256"`
	Interpreter string `json:"interpreter"`
	Privileged  *bool  `json:"privileged"`
}

// ApproveScript approves a script as the administrator saw it: a change of
// content, interpreter or privilege in between is not approved.
func (s *Service) ApproveScript(ctx context.Context, actor events.Actor, id uuid.UUID, seen ScriptApproval) (Script, error) {
	if seen.SHA256 == "" || seen.Interpreter == "" || seen.Privileged == nil {
		return Script{}, invalid("geef de SHA-256, de interpreter en de rechten van het script dat je goedkeurt")
	}
	x, err := scanScript(s.pool.QueryRow(ctx, `UPDATE mon_scripts SET approved_sha256 = sha256, approved_by = $2, approved_at = now()
		WHERE id = $1 AND sha256 = lower($3) AND interpreter = $4 AND privileged = $5 RETURNING `+scriptCols,
		id, actor.ID, seen.SHA256, seen.Interpreter, *seen.Privileged))
	if errors.Is(err, pgx.ErrNoRows) {
		if x, err = s.script(ctx, id); err != nil {
			return x, err
		}
		return x, stale("het script is intussen gewijzigd; bekijk het opnieuw voor je het goedkeurt")
	}
	if err != nil {
		return x, err
	}
	s.audit(ctx, actor, "mon_script", id, EventScriptApproved, map[string]any{"name": x.Name, "sha256": x.SHA256,
		"interpreter": x.Interpreter, "privileged": x.Privileged})
	return x, nil
}

// DeleteScript removes a script; items that use it get an error value.
func (s *Service) DeleteScript(ctx context.Context, actor events.Actor, id uuid.UUID) error {
	var name string
	if err := s.pool.QueryRow(ctx, `DELETE FROM mon_scripts WHERE id = $1 RETURNING name`, id).Scan(&name); err != nil {
		return dbErr(err)
	}
	s.audit(ctx, actor, "mon_script", id, EventScriptDeleted, map[string]any{"name": name})
	return nil
}

// scriptQuery fills the script of a cf.script key, or tells why it cannot
// run.
func (s *Service) scriptQuery(ctx context.Context, key string) (protocol.ItemQuery, error) {
	_, params := ParseKey(key)
	if len(params) == 0 || params[0] == "" {
		return protocol.ItemQuery{}, errors.New("geef de naam van het script: cf.script[naam,argumenten]")
	}
	if len(params)-1 > protocol.MaxScriptArgs {
		return protocol.ItemQuery{}, errors.New("hoogstens 9 argumenten")
	}
	x, err := s.scriptByName(ctx, params[0])
	if errors.Is(err, ErrNotFound) {
		return protocol.ItemQuery{}, errors.New("script " + params[0] + " bestaat niet (Monitoring → Scripts)")
	}
	if err != nil {
		return protocol.ItemQuery{}, err
	}
	if !x.Approved {
		return protocol.ItemQuery{}, errors.New("script " + x.Name + " is niet goedgekeurd (Monitoring → Scripts)")
	}
	return protocol.ItemQuery{Key: key, Script: &protocol.ItemScript{
		Name: x.Name, Interpreter: x.Interpreter, Content: x.Content, SHA256: x.SHA256,
		Args: params[1:], Timeout: x.Timeout, Privileged: x.Privileged,
	}}, nil
}

// scriptAgentError explains the answer of an agent that does not know
// script items yet.
func scriptAgentError(errText string) string {
	if strings.Contains(errText, "niet ondersteund") {
		return "agent te oud voor scripts (protocol 74); werk de agent bij"
	}
	return errText
}

// ScriptRun is the result of a test run of a script on a host.
type ScriptRun struct {
	Value  string  `json:"value"`
	Error  string  `json:"error,omitempty"`
	TookMS float64 `json:"took_ms"`
}

// TestScript runs an approved script once on the agent of a host.
func (s *Service) TestScript(ctx context.Context, id, hostID uuid.UUID, args []string) (ScriptRun, error) {
	x, err := s.script(ctx, id)
	if err != nil {
		return ScriptRun{}, err
	}
	h, err := s.host(ctx, hostID)
	if err != nil {
		return ScriptRun{}, err
	}
	if h.NodeID == nil {
		return ScriptRun{}, invalid("deze host heeft geen ClusterForge-agent")
	}
	if s.agentItems == nil {
		return ScriptRun{}, invalid("agents zijn niet bereikbaar")
	}
	if len(args) > protocol.MaxScriptArgs {
		return ScriptRun{}, invalid("hoogstens 9 argumenten")
	}
	key := protocol.ScriptItemKey + "[" + quoteKeyParam(x.Name)
	for _, a := range args {
		key += "," + quoteKeyParam(a)
	}
	key += "]"
	q, err := s.scriptQuery(ctx, key)
	if err != nil {
		return ScriptRun{}, invalid("%s", err.Error())
	}
	start := time.Now()
	c, cancel := context.WithTimeout(ctx, time.Duration(x.Timeout+10)*time.Second)
	defer cancel()
	res, err := s.agentItems(c, *h.NodeID, protocol.ItemsRequest{Items: []protocol.ItemQuery{q}})
	out := ScriptRun{TookMS: float64(time.Since(start).Microseconds()) / 1000}
	switch {
	case err != nil:
		out.Error = scriptAgentError(agentItemsError(err).Error())
	case res.Error != "":
		out.Error = res.Error
	case len(res.Results) == 1:
		out.Value, out.Error = res.Results[0].Value, scriptAgentError(res.Results[0].Error)
	}
	return out, nil
}

// quoteKeyParam quotes an item key parameter when it needs it.
func quoteKeyParam(p string) string {
	if p == "" || strings.ContainsAny(p, `,[]" `) {
		return `"` + strings.ReplaceAll(p, `"`, `\"`) + `"`
	}
	return p
}
