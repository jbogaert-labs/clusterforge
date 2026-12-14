package httpapi

import (
	"net/http"
	"testing"
)

func TestZabbixProblemDetailInput(t *testing.T) {
	_, c := adminClient(t)
	if s := c.do("GET", "/api/v1/zabbix-problem?eventid=abc", nil, nil); s != http.StatusBadRequest {
		t.Fatalf("ongeldig: %d", s)
	}
	// Zonder Zabbix-instellingen: 409, geen 500.
	if s := c.do("GET", "/api/v1/zabbix-problem?eventid=12", nil, nil); s != http.StatusConflict {
		t.Fatalf("zonder Zabbix: %d", s)
	}
}
