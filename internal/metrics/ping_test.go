package metrics

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPing(t *testing.T) {
	if err := (&Client{}).Ping(context.Background()); err == nil {
		t.Fatal("zonder adres: fout verwacht")
	}
	ok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[]}}`))
	}))
	defer ok.Close()
	if err := NewClient(ok.URL).Ping(context.Background()); err != nil {
		t.Fatalf("werkt: %v", err)
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer bad.Close()
	if err := NewClient(bad.URL).Ping(context.Background()); err == nil {
		t.Fatal("502: fout verwacht")
	}
}
