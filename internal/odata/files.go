package odata

import (
	"bytes"
	"encoding/csv"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/parquet-go/parquet-go"
	"github.com/parquet-go/parquet-go/compress/zstd"
)

// The same tables as files, for scheduled exports: CSV for spreadsheets
// and Parquet for data tools.

// EncodeCSV writes the rows as CSV (RFC 4180) with a header line and a
// UTF-8 byte order mark, which Excel needs to read the text right. Times
// are RFC 3339 in UTC. A text cell that starts with =, +, @ or a - that is
// not a number gets a leading ' so a spreadsheet does not run it as a
// formula.
func EncodeCSV(set *EntitySet, rows []Row) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("\ufeff")
	w := csv.NewWriter(&b)
	head := make([]string, len(set.Props))
	for i, p := range set.Props {
		head[i] = p.Name
	}
	if err := w.Write(head); err != nil {
		return nil, err
	}
	rec := make([]string, len(set.Props))
	for _, r := range rows {
		for i, p := range set.Props {
			rec[i] = csvCell(p.Kind, r[i])
		}
		if err := w.Write(rec); err != nil {
			return nil, err
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}

func csvCell(k Kind, v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		if k == String && formulaLike(x) {
			return "'" + x
		}
		return x
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return ""
		}
		return strconv.FormatFloat(x, 'g', -1, 64)
	case int64:
		return strconv.FormatInt(x, 10)
	case bool:
		return strconv.FormatBool(x)
	case time.Time:
		return x.UTC().Format(time.RFC3339)
	}
	return fmt.Sprint(v)
}

func formulaLike(s string) bool {
	if s == "" {
		return false
	}
	switch s[0] {
	case '=', '+', '@', '\t', '\r':
		return true
	case '-':
		_, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return err != nil
	}
	return false
}

// ParquetSchema is the Parquet schema of a set: every column optional,
// times as UTC timestamps in milliseconds, ids as text.
func ParquetSchema(set *EntitySet) *parquet.Schema {
	g := parquet.Group{}
	for _, p := range set.Props {
		var n parquet.Node
		switch p.Kind {
		case Int:
			n = parquet.Int(64)
		case Double:
			n = parquet.Leaf(parquet.DoubleType)
		case Bool:
			n = parquet.Leaf(parquet.BooleanType)
		case Time:
			n = parquet.Timestamp(parquet.Millisecond)
		default:
			n = parquet.String()
		}
		g[p.Name] = parquet.Optional(n)
	}
	return parquet.NewSchema(set.Type, g)
}

// EncodeParquet writes the rows as one Parquet file, compressed with zstd.
func EncodeParquet(set *EntitySet, rows []Row) ([]byte, error) {
	schema := ParquetSchema(set)
	// A group orders its columns by name: map each property to its column.
	col := make([]int, len(set.Props))
	for i, p := range set.Props {
		leaf, ok := schema.Lookup(p.Name)
		if !ok {
			return nil, fmt.Errorf("parquet: no column %s", p.Name)
		}
		col[i] = leaf.ColumnIndex
	}
	var b bytes.Buffer
	w := parquet.NewWriter(&b, schema, parquet.Compression(&zstd.Codec{}))
	const batch = 1024
	buf := make([]parquet.Row, 0, batch)
	flush := func() error {
		if len(buf) == 0 {
			return nil
		}
		_, err := w.WriteRows(buf)
		buf = buf[:0]
		return err
	}
	for _, r := range rows {
		row := make(parquet.Row, len(set.Props))
		for i, p := range set.Props {
			row[col[i]] = parquetValue(p.Kind, r[i]).Level(0, defLevel(r[i]), col[i])
		}
		buf = append(buf, row)
		if len(buf) == batch {
			if err := flush(); err != nil {
				return nil, err
			}
		}
	}
	if err := flush(); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func defLevel(v any) int {
	if v == nil {
		return 0
	}
	if f, ok := v.(float64); ok && (math.IsNaN(f) || math.IsInf(f, 0)) {
		return 0
	}
	return 1
}

func parquetValue(k Kind, v any) parquet.Value {
	if defLevel(v) == 0 {
		return parquet.NullValue()
	}
	switch x := v.(type) {
	case string:
		return parquet.ByteArrayValue([]byte(x))
	case int64:
		return parquet.Int64Value(x)
	case float64:
		if k == Int {
			return parquet.Int64Value(int64(x))
		}
		return parquet.DoubleValue(x)
	case bool:
		return parquet.BooleanValue(x)
	case time.Time:
		return parquet.Int64Value(x.UnixMilli())
	}
	return parquet.ByteArrayValue([]byte(fmt.Sprint(v)))
}
