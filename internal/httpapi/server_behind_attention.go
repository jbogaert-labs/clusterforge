package httpapi

import (
	"context"

	"github.com/Jonasz1996/clusterforge/internal/httpapi/gen"
)

// serverBehindAttention: this server is older than the schema of its
// database, such as a node that missed an update and then took over.
func (s *Server) serverBehindAttention(context.Context) []gen.AttentionItem {
	if s.selfHost == nil || s.selfHost.SchemaBehind() == nil {
		return nil
	}
	return []gen.AttentionItem{{
		Id: "server-behind", Tone: gen.AttentionItemToneRed, Count: 1, Href: "/instellingen/over",
		Title:  "Deze ClusterForge-server is ouder dan zijn database",
		Detail: s.selfHost.Version,
		Help: ptr("Een nieuwere server heeft de database al bijgewerkt; deze oudere versie kan er fouten op maken. " +
			"Werk deze node bij naar de versie van de andere nodes, of laat een bijgewerkte node overnemen. " +
			"Zolang dit speelt, zet ClusterForge de images van de andere nodes niet gelijk."),
	}}
}
