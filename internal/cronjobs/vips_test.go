package cronjobs

import (
	"net/netip"
	"testing"

	"github.com/google/uuid"

	"github.com/Jonasz1996/clusterforge/internal/store"
)

func TestAppVIPs(t *testing.T) {
	app := store.ListCronVIPsRow{ID: uuid.New(), Address: netip.MustParseAddr("192.168.10.150")}
	db := store.ListCronVIPsRow{ID: uuid.New(), Address: netip.MustParseAddr("192.168.10.151")}
	// Het VIP van de database telt niet naast dat van de app.
	got := appVIPs([]store.ListCronVIPsRow{app, db}, map[uuid.UUID]bool{db.ID: true})
	if len(got) != 1 || got[0].ID != app.ID {
		t.Errorf("met app en database: %+v", got)
	}
	// Alleen het VIP van de database: dat telt.
	if got := appVIPs([]store.ListCronVIPsRow{db}, map[uuid.UUID]bool{db.ID: true}); len(got) != 1 || got[0].ID != db.ID {
		t.Errorf("alleen database: %+v", got)
	}
	// Geen onderdelen: alles blijft.
	if got := appVIPs([]store.ListCronVIPsRow{app, db}, nil); len(got) != 2 {
		t.Errorf("zonder onderdelen: %+v", got)
	}
}
