package gitops

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/Jonasz1996/clusterforge/internal/events"
	"github.com/Jonasz1996/clusterforge/internal/store"
	"github.com/Jonasz1996/clusterforge/internal/templates"
)

// Security review CF-31: an app version given as a release tag (v1.2.3) is
// expected to stay on one commit. ClusterForge remembers the commit per
// cluster, parameter and tag at the first apply; when the tag later points
// elsewhere (moved or re-created upstream), the plan is blocked with code
// tag_moved until the administrator confirms the new commit.

// MovedTag is a release tag that points to another commit than at the
// previous apply on this cluster.
type MovedTag struct {
	Param, Repo, Tag string
	// Was and Now are the full commit SHAs.
	Was, Now string
}

// releaseCommit is the commit a release tag points to now.
type releaseCommit struct {
	param, repo, tag, sha string
}

// tagLookupTimeout bounds the lookups of one plan: GitHub being slow must
// not hold up an apply.
const tagLookupTimeout = 10 * time.Second

// releaseTags resolves the release tags in params (only parameters with a
// GitHub release and a plain version tag) and compares them with what was
// recorded for the cluster. A tag that cannot be resolved is left out and
// logged: the check never blocks an apply because GitHub is unreachable.
func (s *Service) releaseTags(ctx context.Context, clusterID uuid.UUID, tpl *templates.Template, params map[string]any) ([]releaseCommit, []MovedTag, error) {
	finder := templates.Commits
	if finder == nil || tpl == nil {
		return nil, nil, nil
	}
	lctx, cancel := context.WithTimeout(ctx, tagLookupTimeout)
	defer cancel()
	var now []releaseCommit
	var moved []MovedTag
	for i := range tpl.Params {
		p := &tpl.Params[i]
		v, _ := params[p.Name].(string)
		v = strings.TrimSpace(v)
		if p.Release == "" || !templates.IsReleaseTag(v) {
			continue
		}
		tag := v
		if p.ReleaseStripV && !strings.HasPrefix(tag, "v") {
			tag = "v" + tag
		}
		sha, err := finder.TagCommit(lctx, p.Release, tag)
		if err != nil {
			s.log.Warn("release tag not checked", "repo", p.Release, "tag", tag, "err", err)
			continue
		}
		rc := releaseCommit{param: p.Name, repo: p.Release, tag: tag, sha: sha}
		now = append(now, rc)
		var was string
		err = s.pool.QueryRow(ctx, `SELECT commit_sha FROM release_commits WHERE cluster_id = $1 AND param = $2 AND tag = $3`,
			clusterID, rc.param, rc.tag).Scan(&was)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
		case err != nil:
			return nil, nil, err
		case was != sha:
			moved = append(moved, MovedTag{Param: rc.param, Repo: rc.repo, Tag: rc.tag, Was: was, Now: sha})
		}
	}
	return now, moved, nil
}

// movedTagsMsg is the text of a plan blocked by moved tags.
func movedTagsMsg(moved []MovedTag) string {
	parts := make([]string, 0, len(moved))
	for _, m := range moved {
		parts = append(parts, fmt.Sprintf("%s %s (%.7s → %.7s)", m.Repo, m.Tag, m.Was, m.Now))
	}
	return fmt.Sprintf("Een release-tag wijst nu naar een andere commit dan bij de vorige uitrol: %s. "+
		"Iemand heeft de tag verplaatst of opnieuw gemaakt. Bekijk de wijziging en bevestig ze, of kies een andere versie.",
		strings.Join(parts, ", "))
}

// recordReleaseTags stores the commits of the applied release tags, and
// logs each accepted move.
func (s *Service) recordReleaseTags(ctx context.Context, tx pgx.Tx, actor events.Actor, clusterID uuid.UUID, now []releaseCommit, moved []MovedTag) error {
	for _, rc := range now {
		if _, err := tx.Exec(ctx, `INSERT INTO release_commits (cluster_id, param, repo, tag, commit_sha) VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (cluster_id, param, tag) DO UPDATE SET repo = EXCLUDED.repo, commit_sha = EXCLUDED.commit_sha, seen_at = now()
			WHERE release_commits.commit_sha <> EXCLUDED.commit_sha`, clusterID, rc.param, rc.repo, rc.tag, rc.sha); err != nil {
			return err
		}
	}
	for _, m := range moved {
		if err := s.ev.Write(ctx, store.New(tx), events.Event{Actor: actor, SubjectType: "cluster", SubjectID: clusterID.String(), ClusterID: &clusterID,
			Action: "cluster.release_tag_moved", Payload: map[string]any{"param": m.Param, "repo": m.Repo, "tag": m.Tag, "was": m.Was, "now": m.Now}}); err != nil {
			return err
		}
	}
	return nil
}
