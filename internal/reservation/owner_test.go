package reservation

import (
	"context"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cobaltcore-dev/lightstack/internal/database"
	"github.com/cobaltcore-dev/lightstack/internal/database/dbtest"
	"github.com/google/uuid"
)

var (
	testPool        database.DB
	testDBAvailable bool
)

func TestMain(m *testing.M) {
	testPool, testDBAvailable = dbtest.Open("../../migrations")
	code := m.Run()
	dbtest.Close(testPool)
	os.Exit(code)
}

func requireDB(t *testing.T) {
	t.Helper()
	if !testDBAvailable {
		t.Skip("set LIGHTSTACK_TEST_DB_URL to run DB-backed reservation tests")
	}
}

// newTestOwner builds an owner on a node of its own and removes its row when the test ends.
func newTestOwner(t *testing.T, node string) *Owner {
	t.Helper()
	o := NewOwner(testPool, node)
	t.Cleanup(func() { deleteRow(o.ID) })
	return o
}

// insertOwner writes an owner row with the given heartbeat, as a process that is not this one.
func insertOwner(t *testing.T, node string, heartbeat time.Time) string {
	t.Helper()
	id := uuid.NewString()
	if _, err := testPool.Exec(context.Background(),
		`INSERT INTO reservation_owners (owner_id, node_name, last_heartbeat) VALUES ($1, $2, $3)`,
		id, node, heartbeat); err != nil {
		t.Fatalf("insert owner: %v", err)
	}
	t.Cleanup(func() { deleteRow(id) })
	return id
}

func rowExists(t *testing.T, ownerID string) bool {
	t.Helper()
	var exists bool
	if err := testPool.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM reservation_owners WHERE owner_id = $1)`, ownerID).Scan(&exists); err != nil {
		t.Fatalf("check owner %s: %v", ownerID, err)
	}
	return exists
}

func deleteRow(ownerID string) {
	_, _ = testPool.Exec(context.Background(), `DELETE FROM reservation_owners WHERE owner_id = $1`, ownerID)
}

func testNode() string { return "res-" + uuid.NewString()[:8] }

// Register records the owner live on its node, and registering again only refreshes it.
func TestRegister(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	node := testNode()
	o := newTestOwner(t, node)
	if o.Node != node || uuid.Validate(o.ID) != nil {
		t.Fatalf("NewOwner = {ID %q, Node %q}; want a uuid and node %q", o.ID, o.Node, node)
	}
	for range 2 {
		if err := o.Register(ctx); err != nil {
			t.Fatalf("Register: %v", err)
		}
	}
	var gotNode string
	var beat time.Time
	if err := testPool.QueryRow(ctx,
		`SELECT node_name, last_heartbeat FROM reservation_owners WHERE owner_id = $1`, o.ID).Scan(&gotNode, &beat); err != nil {
		t.Fatalf("read the registration: %v", err)
	}
	if gotNode != node || time.Since(beat) > time.Minute {
		t.Errorf("registration = node %q, heartbeat %v; want node %q, a fresh heartbeat", gotNode, beat, node)
	}
}

// A beat restores a registration another process on the node deleted when it took this one
// for stopped, so the claims this process makes afterwards are protected again.
func TestBeatRestoresADeletedRegistration(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	o := newTestOwner(t, testNode())
	if err := o.Register(ctx); err != nil {
		t.Fatalf("Register: %v", err)
	}
	deleteRow(o.ID)
	o.Beat(ctx)
	if !rowExists(t, o.ID) {
		t.Fatal("the beat did not restore the deleted registration")
	}
}

// An owner whose heartbeat is older than StaleAfter counts as stopped.
func TestStaleCutoff(t *testing.T) {
	now := time.Now()
	if got := StaleCutoff(now); !got.Equal(now.Add(-StaleAfter)) {
		t.Errorf("StaleCutoff = %v; want %v", got, now.Add(-StaleAfter))
	}
	if StaleAfter != 2*HeartbeatInterval {
		t.Errorf("StaleAfter = %v; want twice the heartbeat interval (%v)", StaleAfter, 2*HeartbeatInterval)
	}
}

// PruneStopped forgets this node's stopped owners only: live ones, this process's own row
// whatever its heartbeat, and other nodes' rows stay.
func TestPruneStopped(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	node := testNode()
	o := newTestOwner(t, node)
	if err := o.Register(ctx); err != nil {
		t.Fatalf("Register: %v", err)
	}
	stale := time.Now().Add(-2 * StaleAfter)
	if _, err := testPool.Exec(ctx, `UPDATE reservation_owners SET last_heartbeat = $1 WHERE owner_id = $2`, stale, o.ID); err != nil {
		t.Fatalf("age own registration: %v", err)
	}
	stopped := insertOwner(t, node, stale)
	live := insertOwner(t, node, time.Now())
	otherNode := insertOwner(t, node+"-other", stale)

	o.PruneStopped(ctx)

	for id, want := range map[string]bool{stopped: false, live: true, otherNode: true, o.ID: true} {
		if got := rowExists(t, id); got != want {
			t.Errorf("owner %s exists = %v after the prune; want %v", id, got, want)
		}
	}
}

// One pass runs every sweep, then forgets stopped owners — after the sweeps, so none of them
// finds a stopped owner already gone.
func TestSweepRunsEverySweepThenPrunes(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	node := testNode()
	o := newTestOwner(t, node)
	stopped := insertOwner(t, node, time.Now().Add(-2*StaleAfter))

	var order []string
	sweep := func(name string) func(context.Context) {
		return func(context.Context) {
			if !rowExists(t, stopped) {
				t.Errorf("sweep %s ran after the prune", name)
			}
			order = append(order, name)
		}
	}
	o.Sweep(ctx, sweep("a"), sweep("b"))

	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Errorf("sweeps ran %v; want [a b]", order)
	}
	if rowExists(t, stopped) {
		t.Error("the stopped owner was not pruned after the sweeps")
	}
}

// RunSweeps runs a pass per tick and returns when its context ends.
func TestRunSweepsStopsWithItsContext(t *testing.T) {
	requireDB(t)
	o := newTestOwner(t, testNode())
	var passes atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		o.runSweeps(ctx, 10*time.Millisecond, func(context.Context) { passes.Add(1) })
		close(done)
	}()
	deadline := time.After(5 * time.Second)
	for passes.Load() < 2 {
		select {
		case <-deadline:
			t.Fatal("RunSweeps ran fewer than two passes in 5 s")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("RunSweeps did not return after its context ended")
	}
}

// Stop ends the heartbeat loop and removes the registration, so a clean stop leaves no row
// for a successor to reason about.
func TestStopEndsTheHeartbeatAndDeregisters(t *testing.T) {
	requireDB(t)
	ctx := context.Background()
	o := newTestOwner(t, testNode())
	if err := o.Register(ctx); err != nil {
		t.Fatalf("Register: %v", err)
	}
	go o.Heartbeat(ctx)
	stopped := make(chan struct{})
	go func() { o.Stop(); close(stopped) }()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not return")
	}
	if rowExists(t, o.ID) {
		t.Error("Stop left the registration behind")
	}
}
