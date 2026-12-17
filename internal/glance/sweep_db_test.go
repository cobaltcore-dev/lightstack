package glance

import (
	"context"
	"database/sql"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/reservation"
	"github.com/google/uuid"
)

// claimedImage seeds an image in status, claimed by owner on node (empty owner: no claim), with
// data in svc's store.
func claimedImage(t *testing.T, svc *Service, status, node, owner string) string {
	t.Helper()
	ctx := context.Background()
	id := uuid.NewString()
	var reservedBy, reservedOwner any
	if owner != "" {
		reservedBy, reservedOwner = node, owner
	}
	if _, err := testPool.Exec(ctx,
		`INSERT INTO images (id, name, project_id, status, visibility, disk_format, container_format, reserved_by, reserved_owner)
		 VALUES ($1, 'claimed', $2, $3, 'private', 'raw', 'bare', $4, $5)`,
		id, seededProjectID, status, reservedBy, reservedOwner); err != nil {
		t.Fatalf("seed an image: %v", err)
	}
	t.Cleanup(func() { _, _ = testPool.Exec(context.Background(), "DELETE FROM images WHERE id = $1", id) })
	if _, _, err := svc.imageStore.UploadImage(ctx, id, strings.NewReader("partial")); err != nil {
		t.Fatalf("store data for %s: %v", id, err)
	}
	return id
}

// claimOf reads an image's status and claim straight from the database.
func claimOf(t *testing.T, id string) (status string, reservedBy, reservedOwner sql.NullString) {
	t.Helper()
	if err := testPool.QueryRow(context.Background(),
		`SELECT status, reserved_by, reserved_owner FROM images WHERE id = $1`, id).Scan(&status, &reservedBy, &reservedOwner); err != nil {
		t.Fatalf("read image %s: %v", id, err)
	}
	return status, reservedBy, reservedOwner
}

func storedData(t *testing.T, svc *Service, id string) bool {
	t.Helper()
	exists, err := svc.imageStore.ImageExists(context.Background(), id)
	if err != nil {
		t.Fatalf("ImageExists(%s): %v", id, err)
	}
	return exists
}

// insertOwner registers another process's liveness row with the given heartbeat.
func insertOwner(t *testing.T, node string, heartbeat time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := testPool.Exec(context.Background(),
		`INSERT INTO reservation_owners (owner_id, node_name, last_heartbeat) VALUES ($1, $2, $3)`,
		id, node, heartbeat); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	t.Cleanup(func() {
		_, _ = testPool.Exec(context.Background(), `DELETE FROM reservation_owners WHERE owner_id = $1`, id)
	})
	return id
}

// The sweep sets an image a stopped process left mid-write to killed, upstream's failed-upload
// status, and leaves its data for the image's delete to reclaim (SPEC-038 FR-020, research R12).
// Everything a live process holds, on this node or another, is left alone.
func TestSweepKillsImagesAStoppedProcessLeftMidWrite(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	svc := newGlanceTestService(t)
	node := svc.owner.Node
	if err := svc.owner.Register(ctx); err != nil {
		t.Fatalf("register: %v", err)
	}
	stopped := insertOwner(t, node, time.Now().Add(-2*reservation.StaleAfter))
	live := insertOwner(t, node, time.Now())
	elsewhere := insertOwner(t, node+"-other", time.Now().Add(-2*reservation.StaleAfter))

	ownLive := claimedImage(t, svc, "importing", node, svc.owner.ID)
	defer svc.inFlight.hold(ownLive)() // a request of this process is still writing it
	saving := claimedImage(t, svc, "saving", node, stopped)
	importing := claimedImage(t, svc, "importing", node, stopped)
	untouched := map[string]string{
		claimedImage(t, svc, "saving", node, live): "saving",
		ownLive: "importing",
		claimedImage(t, svc, "saving", node+"-other", elsewhere): "saving",
		claimedImage(t, svc, "queued", node, ""):                 "queued",
		claimedImage(t, svc, "active", node, ""):                 "active",
	}

	svc.SweepInterruptedWrites(ctx)

	for _, id := range []string{saving, importing} {
		status, by, owner := claimOf(t, id)
		if status != "killed" || by.Valid || owner.Valid {
			t.Errorf("image %s = %q, claim (%v, %v) after the sweep; want killed, claim cleared", id, status, by, owner)
		}
		if !storedData(t, svc, id) {
			t.Errorf("the sweep removed image %s's data; want it kept for the image's delete", id)
		}
	}
	for id, want := range untouched {
		if status, _, _ := claimOf(t, id); status != want {
			t.Errorf("image %s = %q after the sweep; want it left %q", id, status, want)
		}
	}
}

// A killed image takes no new data, and its delete reclaims what the stopped process stored.
func TestKilledImageRefusesDataAndDeletes(t *testing.T) {
	requireDB(t)
	svc := newGlanceTestService(t)
	r := newGlanceTestRouterForService(t, svc)
	id := claimedImage(t, svc, "killed", svc.owner.Node, "")

	if code, body := doReqBody(r, http.MethodPut, "/images/"+id+"/file", "data", hdr(seededProjectID, "member")); code != http.StatusConflict {
		t.Errorf("upload to a killed image = %d %s; want 409", code, body)
	}
	if code, body := doReq(r, http.MethodDelete, "/images/"+id, hdr(seededProjectID, "member")); code != http.StatusNoContent {
		t.Fatalf("delete a killed image = %d %s; want 204", code, body)
	}
	if storedData(t, svc, id) {
		t.Error("deleting the killed image left its data in the store")
	}
}

// The claim records this node and process; the finalise and the undo clear it. A finalise or an
// undo that comes after the sweep killed the image changes nothing: killed is terminal.
func TestDataClaimLifecycle(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	svc := newGlanceTestService(t)
	node, self := svc.owner.Node, svc.owner.ID

	t.Run("claim then finish", func(t *testing.T) {
		id := claimedImage(t, svc, "queued", node, "")
		if ok, err := svc.claimImageData(ctx, id, "saving"); err != nil || !ok {
			t.Fatalf("claimImageData = %v, %v; want true, nil", ok, err)
		}
		if status, by, owner := claimOf(t, id); status != "saving" || by.String != node || owner.String != self {
			t.Fatalf("after the claim: %q, (%v, %v); want saving, (%s, %s)", status, by, owner, node, self)
		}
		if ok, _ := svc.claimImageData(ctx, id, "saving"); ok {
			t.Error("a second claim of a claimed image succeeded")
		}
		if err := svc.finishImageData(ctx, id, "saving", 7, false, "md5"); err != nil {
			t.Fatalf("finishImageData: %v", err)
		}
		if status, by, owner := claimOf(t, id); status != "active" || by.Valid || owner.Valid {
			t.Errorf("after the finish: %q, (%v, %v); want active, claim cleared", status, by, owner)
		}
	})

	t.Run("claim then abandon", func(t *testing.T) {
		id := claimedImage(t, svc, "queued", node, "")
		if ok, err := svc.claimImageData(ctx, id, "importing"); err != nil || !ok {
			t.Fatalf("claimImageData = %v, %v", ok, err)
		}
		svc.abandonImageData(id, "importing")
		if status, by, owner := claimOf(t, id); status != "queued" || by.Valid || owner.Valid {
			t.Errorf("after the undo: %q, (%v, %v); want queued, claim cleared", status, by, owner)
		}
		if storedData(t, svc, id) {
			t.Error("the undo left the partial data in the store")
		}
	})

	t.Run("finish and abandon after the sweep", func(t *testing.T) {
		id := claimedImage(t, svc, "killed", node, "")
		if err := svc.finishImageData(ctx, id, "saving", 7, false, "md5"); err == nil {
			t.Error("finishImageData on a killed image succeeded; want an error")
		}
		svc.abandonImageData(id, "saving")
		if status, _, _ := claimOf(t, id); status != "killed" {
			t.Errorf("after a late undo the image is %q; want it still killed", status)
		}
	})
}

// A claim of this process that no request of it holds any more is what an undo left behind when
// its reset failed (a database outage, a write lock held past the lock wait): the sweep returns it
// to queued, the state the undo meant, so a retry can claim it. A claim a request still holds is
// left alone, and the data is not touched: the undo already deleted it, and a write that starts
// after the reset replaces whatever is left (SPEC-038 FR-020).
func TestSweepReturnsOwnLeftoverClaimsToQueued(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	svc := newGlanceTestService(t)
	node, self := svc.owner.Node, svc.owner.ID
	if err := svc.owner.Register(ctx); err != nil {
		t.Fatalf("register: %v", err)
	}
	leftSaving := claimedImage(t, svc, "saving", node, self)
	leftImporting := claimedImage(t, svc, "importing", node, self)
	held := claimedImage(t, svc, "saving", node, self)
	defer svc.inFlight.hold(held)()

	svc.SweepInterruptedWrites(ctx)

	for _, id := range []string{leftSaving, leftImporting} {
		if status, by, owner := claimOf(t, id); status != "queued" || by.Valid || owner.Valid {
			t.Errorf("own leftover %s = %q, claim (%v, %v) after the sweep; want queued, claim cleared", id, status, by, owner)
		}
	}
	if status, by, owner := claimOf(t, held); status != "saving" || owner.String != self || by.String != node {
		t.Errorf("held claim = %q, (%v, %v) after the sweep; want it left saving, claimed by this process", status, by, owner)
	}
}

// A hold is counted, so a second request's failed claim of an image another request is writing
// does not release the first's hold.
func TestInFlightHoldsAreCounted(t *testing.T) {
	var w writeHolds
	first := w.hold("img")
	second := w.hold("img")
	second()
	if !w.holds("img") {
		t.Fatal("releasing one of two holds released the image")
	}
	first()
	if w.holds("img") {
		t.Fatal("the image is still held after both holds were released")
	}
}

// No request can hold an image, and so claim it, between the sweep's check that none holds it and
// its reset. Otherwise the reset, compare-and-set on the status and this process, would match a
// retry's live claim: a newer write of the same image by the same process, which then fails, and
// meanwhile the image would be queued under a live writer.
func TestNoHoldDuringTheLeftoverReset(t *testing.T) {
	var w writeHolds
	release := w.hold("held")
	defer release()
	var reset []string
	w.withUnheld([]string{"held", "left"}, func(unheld []string) {
		reset = unheld
		holding := make(chan struct{})
		go func() {
			defer w.hold("left")()
			close(holding)
		}()
		select {
		case <-holding:
			t.Error("a request held the image while the sweep was resetting it")
		case <-time.After(100 * time.Millisecond):
		}
	})
	if !slices.Equal(reset, []string{"left"}) {
		t.Errorf("reset %v; want only the unheld [left]", reset)
	}
}

// The undo waits for a write lock another request holds as long as the backend's own bounded lock
// wait allows (constitution Article III), not a shorter deadline of its own: a held lock that
// outlasts one second but not the lock wait no longer leaves the image claimed.
func TestAbandonWaitsOutAHeldWriteLock(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	svc := newGlanceTestService(t)
	id := claimedImage(t, svc, "saving", svc.owner.Node, svc.owner.ID)
	tx, err := testPool.Begin(ctx)
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	if _, err := tx.Exec(ctx, "UPDATE images SET updated_at = $1 WHERE id = $2", time.Now(), id); err != nil {
		_ = tx.Rollback(ctx)
		t.Fatalf("lock the image: %v", err)
	}
	released := make(chan struct{})
	go func() {
		defer close(released)
		time.Sleep(2 * time.Second) // past the old one-second deadline, inside the lock wait
		_ = tx.Commit(ctx)
	}()
	svc.abandonImageData(id, "saving")
	<-released
	if status, by, owner := claimOf(t, id); status != "queued" || by.Valid || owner.Valid {
		t.Errorf("after an undo behind a held lock: %q, (%v, %v); want queued, claim cleared", status, by, owner)
	}
}
