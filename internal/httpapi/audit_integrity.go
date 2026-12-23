package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// Backlog 75: de hashketen over het logboek. GET geeft de laatste uitkomst
// (de server kijkt elke dag na), POST kijkt nu na. Alleen voor beheerders.

func (s *Server) GetAuditIntegrity(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.seal == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "de hashketen staat niet aan op deze server")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"last": s.seal.Last()})
}

func (s *Server) CheckAuditIntegrity(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.seal == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "de hashketen staat niet aan op deze server")
		return
	}
	// Eerst zegelen wat al lang genoeg klaar is, zodat de uitkomst over
	// zoveel mogelijk regels gaat.
	if _, err := s.seal.Seal(r.Context()); err != nil {
		s.internalError(w, r, err)
		return
	}
	res, err := s.seal.Verify(r.Context())
	if err != nil {
		s.internalError(w, r, err)
		return
	}
	s.attnCache.clear()
	writeJSON(w, http.StatusOK, map[string]any{"last": res})
}

// GetAuditSeals geeft alle zegels als CSV (backlog 99).
func (s *Server) GetAuditSeals(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireAdmin(w, r); !ok {
		return
	}
	if s.seal == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "de hashketen staat niet aan op deze server")
		return
	}
	allowSlowDownload(w)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="clusterforge-zegels-%s.csv"`, time.Now().Format("2006-01-02")))
	w.Header().Set("Cache-Control", "no-store")
	if _, err := s.seal.ExportCSV(r.Context(), w); err != nil {
		// De kop is al weg; de fout staat alleen in de log.
		s.log.Warn("zegels exporteren", "err", err)
	}
}

// auditIntegrityAttention: een rode regel als de laatste controle iets
// vond. Een verwijderde of gewijzigde regel gebeurt niet per ongeluk.
func (s *Server) auditIntegrityAttention(ctx context.Context) []gen.AttentionItem {
	if s.seal == nil {
		return nil
	}
	var out []gen.AttentionItem
	// Backlog 82: het zegelen loopt achter. Een regel wacht normaal hoogstens
	// anderhalve minuut; een uur betekent dat het zegelen stilvalt.
	if n, oldest, err := s.seal.Lag(ctx); err == nil && n > 0 && oldest != nil && time.Since(*oldest) > time.Hour {
		out = append(out, gen.AttentionItem{Id: "audit-seal-lag", Tone: gen.AttentionItemToneAmber, Count: int(n), Href: "/logboek",
			Title:  plural(int(n), "regel in het logboek wacht", "regels in het logboek wachten") + " al meer dan een uur op een zegel",
			Detail: "de oudste sinds " + oldest.Local().Format("2/1 15:04"),
			Help: ptr("ClusterForge zegelt het logboek elke minuut; zolang dat stilligt, valt een wijziging aan die regels niet op. " +
				"Kijk in de log van de server naar 'logboek zegelen mislukt' (vaak de database) en herstart de server als het blijft hangen. " +
				"Daarna zegelt hij alles in één keer bij.")})
	}
	res := s.seal.Last()
	if res == nil || len(res.Problems) == 0 {
		return out
	}
	n := len(res.Problems) + int(res.More)
	return append(out, gen.AttentionItem{Id: "audit-integrity", Tone: gen.AttentionItemToneRed, Count: n, Href: "/logboek",
		Title:  plural(n, "regel in het logboek is", "regels in het logboek zijn") + " gewijzigd of verwijderd",
		Detail: fmt.Sprintf("hashketen nagekeken op %s", res.CheckedAt.Local().Format("2/1 15:04")),
		Help: ptr("Het logboek is append-only; zo'n wijziging kan alleen iemand met beheerrechten op de database, die de beveiliging bewust " +
			"omzeilde. Open Logboek → Echtheid: daar staat welke regels. Bewaar een back-up van de database van nu, kijk na wie toegang heeft " +
			"tot de database-server, en vergelijk met een oudere back-up wat er stond.")})
}
