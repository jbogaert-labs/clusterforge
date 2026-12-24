package dockerhost

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

// What a read-only user sees of Docker: everything, without what holds a
// secret. Docker shows the environment of a container in several places, and
// Compose fills in secrets in commands, labels and volume options too.

// ErrAdminOnly: only an administrator may do this read.
var ErrAdminOnly = errors.New("alleen voor beheerders")

// hidden stands for a value a read-only user does not see.
const hidden = "•••"

// viewerMay says whether a read-only user may send this read. With ps_args
// the list of processes can include their environment, and a read of the
// distribution makes the node contact the registry in the path.
func viewerMay(path string, query map[string]string) error {
	if _, ok := query["ps_args"]; ok || strings.HasPrefix(path, "/distribution/") {
		return ErrAdminOnly
	}
	return nil
}

// forViewer takes from an answer of Docker what a read-only user does not
// see: the values of environment variables, the arguments of commands, and
// labels and options with the name of a secret.
func forViewer(data json.RawMessage) json.RawMessage {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return json.RawMessage("null")
	}
	out, err := json.Marshal(hide(v))
	if err != nil {
		return json.RawMessage("null")
	}
	return out
}

func hide(v any) any {
	switch x := v.(type) {
	case []any:
		for i, e := range x {
			x[i] = hide(e)
		}
	case map[string]any:
		hideProcesses(x)
		// Without an entrypoint Cmd starts with the program.
		entry, _ := x["Entrypoint"].([]any)
		for k, e := range x {
			switch k {
			case "Env":
				x[k] = each(e, func(s string) string {
					name, _, _ := strings.Cut(s, "=")
					return name + "=" + hidden
				})
			case "Entrypoint", "Test":
				x[k] = programOnly(e, 1)
			case "Args":
				x[k] = programOnly(e, 0)
			case "Cmd":
				if len(entry) > 0 {
					x[k] = programOnly(e, 0)
				} else {
					x[k] = programOnly(e, 1)
				}
			case "Command", "CreatedBy":
				if s, ok := e.(string); ok {
					x[k] = program(s)
				}
			case "Action", "status":
				// exec_create and exec_start name the command of a check.
				if s, ok := e.(string); ok && strings.HasPrefix(s, "exec_") {
					x[k], _, _ = strings.Cut(s, ":")
				}
			case "Labels", "Options", "DriverOpts", "Attributes":
				x[k] = named(e)
			case "LogConfig":
				if lc, ok := e.(map[string]any); ok {
					lc["Config"] = named(lc["Config"])
				}
			default:
				x[k] = hide(e)
			}
		}
	}
	return v
}

// hideProcesses does the command column of a list of processes.
func hideProcesses(m map[string]any) {
	titles, _ := m["Titles"].([]any)
	rows, _ := m["Processes"].([]any)
	for i, t := range titles {
		if t != "CMD" && t != "COMMAND" {
			continue
		}
		for _, r := range rows {
			if row, ok := r.([]any); ok && i < len(row) {
				if s, ok := row[i].(string); ok {
					row[i] = program(s)
				}
			}
		}
	}
}

// program keeps the program of a command line.
func program(s string) string {
	name, _, more := strings.Cut(strings.TrimSpace(s), " ")
	if !more {
		return name
	}
	return name + " " + hidden
}

// programOnly keeps the first n parts of a command.
func programOnly(v any, n int) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	list = each(list, func(s string) string { return program(s) }).([]any)
	if len(list) <= n {
		return list
	}
	return append(slices.Clip(list[:n]), hidden)
}

func each(v any, f func(string) string) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}
	for i, e := range list {
		if s, ok := e.(string); ok {
			list[i] = f(s)
		}
	}
	return list
}

var (
	secretName = regexp.MustCompile(`(?i)pass|pwd|secret|token|key|auth|cred`)
	urlSecret  = regexp.MustCompile(`(://[^\s/@:]*:)[^\s/@]+@`)
	optSecret  = regexp.MustCompile(`(?i)([a-z_-]*(?:pass|pwd|secret|token|key|cred)[a-z_-]*=)[^,]*`)
)

// named hides the values of labels and options with the name of a secret. An
// option such as o of a network volume holds several, separated by commas.
func named(v any) any {
	m, ok := v.(map[string]any)
	if !ok {
		return v
	}
	for k, e := range m {
		s, ok := e.(string)
		switch {
		case !ok || s == "":
		case secretName.MatchString(k):
			m[k] = hidden
		default:
			m[k] = urlSecret.ReplaceAllString(optSecret.ReplaceAllString(s, "${1}"+hidden), "${1}"+hidden+"@")
		}
	}
	return m
}
