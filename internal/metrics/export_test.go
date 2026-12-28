package metrics

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Export asks for the stored samples of some series and reads the JSON
// lines of the answer.
func TestExport(t *testing.T) {
	var form map[string][]string
	answer, status := "", http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/export" {
			t.Errorf("asked %s %s", r.Method, r.URL.Path)
		}
		_ = r.ParseForm()
		form = r.PostForm
		w.WriteHeader(status)
		_, _ = io.WriteString(w, answer)
	}))
	defer srv.Close()
	c := NewClient(srv.URL + "/")
	ctx := context.Background()
	start, end := time.UnixMilli(1766900000250), time.UnixMilli(1766903600000)

	answer = `{"metric":{"__name__":"cfmon_value","host_id":"h1","key":"cpu[\"a\",b]"},"values":[1.5,null,3],"timestamps":[1766900001000,1766900061000,1766900121500]}
{"metric":{"__name__":"cfmon_value","host_id":"h2","key":"cpu"},"values":[],"timestamps":[]}
`
	selectors := []string{`cfmon_value{host_id="h1",key="cpu[\"a\",b]"}`, `cfmon_value{host_id="h2",key="cpu"}`}
	got, err := c.Export(ctx, selectors, start, end)
	if err != nil {
		t.Fatal(err)
	}
	want := []Stored{
		{Labels: map[string]string{"__name__": "cfmon_value", "host_id": "h1", "key": `cpu["a",b]`}, Timestamps: []int64{1766900001000, 1766900121500}, Values: []float64{1.5, 3}},
		{Labels: map[string]string{"__name__": "cfmon_value", "host_id": "h2", "key": "cpu"}, Timestamps: []int64{}, Values: []float64{}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
	if !reflect.DeepEqual(form["match[]"], selectors) || form["start"][0] != "1766900000.250" || form["end"][0] != "1766903600.000" {
		t.Errorf("form %v", form)
	}

	// Nothing stored is an empty answer, not an error.
	answer = ""
	if got, err := c.Export(ctx, selectors, start, end); err != nil || len(got) != 0 {
		t.Errorf("empty answer: %v, %v", got, err)
	}
	// An answer that was cut off, one that makes no sense and a refusal
	// are errors: half a history is worse than none.
	for _, bad := range []string{
		`{"metric":{"key":"cpu"},"values":[1,2],"timest`,
		`{"metric":{"key":"cpu"},"values":[1,2],"timestamps":[1]}`,
		`not json`,
	} {
		answer = bad
		if _, err := c.Export(ctx, selectors, start, end); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
	answer, status = "cannot parse `match[]`", http.StatusBadRequest
	if _, err := c.Export(ctx, selectors, start, end); err == nil || !strings.Contains(err.Error(), "400") {
		t.Errorf("refusal: %v", err)
	}
	if _, err := NewClient("").Export(ctx, selectors, start, end); err != ErrDisabled {
		t.Errorf("without a store: %v", err)
	}
}
