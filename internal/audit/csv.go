package audit

import (
	"context"
	"encoding/csv"
	"io"
	"strings"
	"time"
)

// CSVHeader zijn de kolommen van de CSV-export (backlog 40).
var CSVHeader = []string{"tijd", "soort", "categorie", "wat", "door", "namens", "onderwerp", "naam", "cluster", "node", "taak", "ip", "wijzigingen"}

// ExportCSV schrijft het logboek als CSV voor een rekenblad: puntkomma als
// scheiding en een UTF-8-BOM, zoals Excel in België en Nederland het
// verwacht. De tijd staat in loc.
func (s *Service) ExportCSV(ctx context.Context, f Filter, w io.Writer, loc *time.Location, flush func() error) (int, error) {
	if _, err := io.WriteString(w, "\ufeff"); err != nil {
		return 0, err
	}
	cw := csv.NewWriter(w)
	cw.Comma = ';'
	if err := cw.Write(CSVHeader); err != nil {
		return 0, err
	}
	return s.export(ctx, f, func(e Entry) error { return cw.Write(csvRow(e, loc)) }, func() error {
		cw.Flush()
		if err := cw.Error(); err != nil {
			return err
		}
		return flush()
	})
}

func csvRow(e Entry, loc *time.Location) []string {
	ref := func(r *Ref) string {
		if r == nil {
			return ""
		}
		return r.Name
	}
	var changes []string
	for _, c := range e.Changes {
		changes = append(changes, c.Label+": "+c.From+" → "+c.To)
	}
	ip := ""
	if e.IP != nil {
		ip = *e.IP
	}
	row := []string{e.Ts.In(loc).Format("2006-01-02 15:04:05"), e.Action, e.Category, e.Summary, e.Actor.Name, ref(e.OnBehalfOf),
		e.Subject.Type, e.Subject.Name, ref(e.Cluster), ref(e.Node), ref(e.Job), ip, strings.Join(changes, "; ")}
	for i, v := range row {
		row[i] = cell(v)
	}
	return row
}

// cell maakt een waarde veilig voor een rekenblad: wat met =, +, -, @ of
// een tab begint, zou Excel als formule lezen (CSV-injectie); er komt een
// apostrof voor.
func cell(v string) string {
	if v != "" && strings.ContainsRune("=+-@\t\r", rune(v[0])) {
		return "'" + v
	}
	return v
}
