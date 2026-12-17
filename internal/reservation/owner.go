// Package reservation is the process's liveness registry for reservations around external work
// (constitution, Article II, "reservation around external work"). A reservation — a volume or
// snapshot in creating, an image in saving or importing — is owned by the process that made it,
// not merely by its node: every process on a node shares the node name, so a correction keyed on
// the node name alone would reclaim a live sibling's work (a rolling update's surged pod, a second
// stub replica, a manually started second daemon). Each live process heartbeats one row in
// reservation_owners; a service's sweep corrects a reservation only once its owner has stopped —
// its heartbeat has gone stale (SPEC-028 FR-033, SPEC-038 FR-020).
//
// One Owner serves every service of the process: one liveness, however many services reserve.
package reservation

import (
	"context"
	"fmt"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
)

const (
	// HeartbeatInterval is how often a live owner refreshes its liveness.
	HeartbeatInterval = 30 * time.Second
	// StaleAfter is how old an owner's heartbeat must be before a sweep treats it as stopped —
	// twice the interval, so a single missed beat is not a stop.
	StaleAfter = 2 * HeartbeatInterval
	// sweepInterval is how often the sweeps re-run after startup, so a crashed owner skipped while
	// its heartbeat was still fresh — a restart within the stale window — is corrected once that
	// heartbeat expires. The startup pass alone would never revisit it.
	sweepInterval = StaleAfter
)

// Owner is this process as the owner of the reservations it makes: its id, recorded as a
// reservation's owner, and the node it runs on, recorded as the reservation's node.
type Owner struct {
	ID   string
	Node string

	pool       database.DB
	stop, done chan struct{}
}

// NewOwner returns this process's owner on node, with a fresh id. It is not registered yet.
func NewOwner(pool database.DB, node string) *Owner {
	return &Owner{
		ID:   uuid.NewString(),
		Node: node,
		pool: pool,
		stop: make(chan struct{}),
		done: make(chan struct{}),
	}
}

// Register records this process as a live owner on its node. It must run before the startup
// sweep, so the sweep can tell this process's reservations from a stopped predecessor's. Its
// failure is fatal to the caller: without a live registration this process's own reservations
// would look ownerless, and a sibling could correct them.
func (o *Owner) Register(ctx context.Context) error {
	if _, err := o.pool.Exec(ctx, `
		INSERT INTO reservation_owners (owner_id, node_name, last_heartbeat)
		VALUES ($1, $2, $3)
		ON CONFLICT (owner_id) DO UPDATE SET node_name = EXCLUDED.node_name, last_heartbeat = EXCLUDED.last_heartbeat
	`, o.ID, o.Node, time.Now()); err != nil {
		return fmt.Errorf("registering reservation owner %s: %w", o.ID, err)
	}
	return nil
}

// Heartbeat refreshes this owner's liveness every HeartbeatInterval until Stop or ctx ends. Run it
// in its own goroutine.
func (o *Owner) Heartbeat(ctx context.Context) {
	ticker := time.NewTicker(HeartbeatInterval)
	defer ticker.Stop()
	defer close(o.done)
	for {
		select {
		case <-ticker.C:
			o.Beat(ctx)
		case <-o.stop:
			return
		case <-ctx.Done():
			return
		}
	}
}

// Beat refreshes this owner's liveness once. If the registration is gone — a process sharing this
// node found the heartbeat stale and pruned it — it registers again, as upstream's services
// recreate their own record when they find it gone (cinder/service.py, report_state). Otherwise
// every later reservation of this process would look ownerless to that process's sweep until a
// restart.
func (o *Owner) Beat(ctx context.Context) {
	tag, err := o.pool.Exec(ctx,
		`UPDATE reservation_owners SET last_heartbeat = $1 WHERE owner_id = $2`, time.Now(), o.ID)
	if err != nil {
		log.Error().Err(err).Str("owner", o.ID).Msg("reservation-owner heartbeat failed")
		return
	}
	if tag.RowsAffected() > 0 {
		return
	}
	log.Warn().Str("owner", o.ID).Str("node", o.Node).
		Msg("reservation-owner registration was gone: another process on this node took this one for stopped and may have corrected its in-flight reservations; registering again")
	if err := o.Register(ctx); err != nil {
		log.Error().Err(err).Str("owner", o.ID).Msg("re-registering the reservation owner failed")
	}
}

// Stop ends the heartbeat and deregisters this owner, so a clean stop leaves no stale row for a
// successor to reason about. Heartbeat must be running.
func (o *Owner) Stop() {
	close(o.stop)
	<-o.done
	if _, err := o.pool.Exec(context.Background(),
		`DELETE FROM reservation_owners WHERE owner_id = $1`, o.ID); err != nil {
		log.Warn().Err(err).Str("owner", o.ID).Msg("failed to deregister reservation owner on shutdown")
	}
}

// StaleCutoff is the heartbeat instant at or before which an owner counts as stopped.
func StaleCutoff(now time.Time) time.Time {
	return now.Add(-StaleAfter)
}

// PruneStopped forgets this node's stopped owners, so the table does not grow across crashes. A
// live owner (fresh heartbeat) is kept, and so is this process's own registration, whatever its
// heartbeat says; other nodes' owners are theirs to prune.
func (o *Owner) PruneStopped(ctx context.Context) {
	if _, err := o.pool.Exec(ctx,
		`DELETE FROM reservation_owners WHERE node_name = $1 AND last_heartbeat <= $2 AND owner_id <> $3`,
		o.Node, StaleCutoff(time.Now()), o.ID); err != nil {
		log.Warn().Err(err).Str("node", o.Node).Msg("reservation sweep: pruning stopped reservation owners failed")
	}
}

// Sweep runs one pass: every service's sweep, then PruneStopped. The prune comes after every sweep,
// so no sweep of the pass finds a stopped owner already forgotten. main runs a pass before the
// listeners open: no request may meet a reservation this node stopped working on.
func (o *Owner) Sweep(ctx context.Context, sweeps ...func(context.Context)) {
	for _, sweep := range sweeps {
		sweep(ctx)
	}
	o.PruneStopped(ctx)
}

// RunSweeps runs a pass every stale window until ctx ends. A pass keeps the live-owner protection,
// so it only ever corrects a stopped owner's reservations and is safe to run while serving. Run it
// in its own goroutine.
func (o *Owner) RunSweeps(ctx context.Context, sweeps ...func(context.Context)) {
	o.runSweeps(ctx, sweepInterval, sweeps...)
}

func (o *Owner) runSweeps(ctx context.Context, interval time.Duration, sweeps ...func(context.Context)) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			o.Sweep(ctx, sweeps...)
		case <-ctx.Done():
			return
		}
	}
}
