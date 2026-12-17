package glance

import (
	"context"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/reservation"
	"github.com/rs/zerolog/log"
)

// SweepInterruptedWrites sets the images a stopped process on this node left mid-write — an
// upload in saving, a web-download import in importing — to killed, upstream's status for an
// image whose data upload failed, and clears their claim (SPEC-038 FR-020, research R12). main runs
// it in the reservation owner's passes: at startup, before the listeners open, and then every stale
// window (reservation.Owner.Sweep, RunSweeps).
//
// It leaves the stored data where it is: deleting the killed image reclaims it, as for any image,
// which is the reservation exception's fourth limit as written (constitution, Article II). killed is
// terminal, so a writer that had only missed its heartbeats and is still writing can never meet a
// second writer on the same image; its own finalise then matches no row, and its undo leaves the
// image killed.
//
// A claim whose owner is still heartbeating is left alone, so a second process sharing this node
// never corrects a live sibling's write; so are this process's own claims, whatever its heartbeat
// says, and other nodes' claims, which are theirs to correct.
func (svc *Service) SweepInterruptedWrites(ctx context.Context) {
	tag, err := svc.pool.Exec(ctx, `
		UPDATE images SET status = 'killed', reserved_by = NULL, reserved_owner = NULL, updated_at = $1
		 WHERE status IN ('saving', 'importing') AND reserved_by = $2
		   AND reserved_owner IS NOT NULL AND reserved_owner <> $3
		   AND reserved_owner NOT IN (SELECT owner_id FROM reservation_owners WHERE last_heartbeat > $4)`,
		time.Now(), svc.owner.Node, svc.owner.ID, reservation.StaleCutoff(time.Now()))
	if err != nil {
		log.Error().Err(err).Str("node", svc.owner.Node).Msg("reservation sweep: sweeping interrupted image writes failed")
		return
	}
	if n := tag.RowsAffected(); n > 0 {
		log.Info().Int64("images", n).Str("node", svc.owner.Node).
			Msg("reservation sweep: images a stopped process left mid-write set to killed")
	}
}
