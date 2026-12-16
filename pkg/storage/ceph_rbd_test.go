//go:build ceph

package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/ceph/go-ceph/rados"
)

func TestRBDUnavailableFailsEveryOperation(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		run  func(*CephClient) error
	}{
		{"create volume", func(c *CephClient) error { return c.CreateVolume(ctx, "volume", 1) }},
		{"delete volume", func(c *CephClient) error { return c.DeleteVolume(ctx, "volume") }},
		{"volume exists", func(c *CephClient) error { _, err := c.VolumeExists(ctx, "volume"); return err }},
		{"create snapshot", func(c *CephClient) error { return c.CreateSnapshot(ctx, "volume", "snapshot") }},
		{"delete snapshot", func(c *CephClient) error { return c.DeleteSnapshot(ctx, "volume", "snapshot") }},
		{"volume size", func(c *CephClient) error { _, err := c.GetVolumeSize(ctx, "volume"); return err }},
		{"health", func(c *CephClient) error { return c.Health(ctx) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// This is the state returned after RBD initialization fails.
			c := &CephClient{mode: "rbd"}
			if err := tc.run(c); err == nil {
				t.Fatal("operation succeeded without an initialized RBD connection")
			}
		})
	}
}

func TestRBDHandleAccessorsRejectTypedNil(t *testing.T) {
	var conn *rados.Conn
	var ioctx *rados.IOContext
	for _, value := range []any{nil, "wrong type", conn} {
		c := &CephClient{conn: value}
		if _, ok := c.radosConn(); ok {
			t.Errorf("connection accessor accepted %T (%v)", value, value)
		}
	}
	for _, value := range []any{nil, "wrong type", ioctx} {
		c := &CephClient{ioctx: value}
		if _, ok := c.radosIOContext(); ok {
			t.Errorf("IO context accessor accepted %T (%v)", value, value)
		}
	}
}

func TestRBDCloseClearsHandles(t *testing.T) {
	conn, err := rados.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	c := &CephClient{mode: "rbd", conn: conn}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if c.conn != nil || c.ioctx != nil {
		t.Fatal("closed client retains native handles")
	}
	if err := c.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
}

func TestRBDHealthRequiresAConnectedCluster(t *testing.T) {
	conn, err := rados.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	c := &CephClient{mode: "rbd", conn: conn}
	t.Cleanup(func() { _ = c.Close() })
	_, want := conn.GetClusterStats()
	if want == nil {
		t.Fatal("new connection unexpectedly reports cluster statistics")
	}
	if err := c.Health(context.Background()); !errors.Is(err, want) {
		t.Fatalf("health error=%v; want the connection-state error %v", err, want)
	}
}

func TestRBDCanceledCallsPreserveContextError(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	c := &CephClient{mode: "rbd"}
	for _, call := range []func() error{
		func() error { return c.CreateVolume(ctx, "volume", 1) },
		func() error { return c.DeleteVolume(ctx, "volume") },
		func() error { _, err := c.VolumeExists(ctx, "volume"); return err },
		func() error { return c.CreateSnapshot(ctx, "volume", "snapshot") },
		func() error { return c.DeleteSnapshot(ctx, "volume", "snapshot") },
		func() error { _, err := c.GetVolumeSize(ctx, "volume"); return err },
		func() error { return c.Health(ctx) },
	} {
		if err := call(); !errors.Is(err, context.Canceled) {
			t.Errorf("error=%v; want context.Canceled", err)
		}
	}
}

func TestRBDNativeTimeoutsAreBounded(t *testing.T) {
	conn, err := rados.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	c := &CephClient{conn: conn, timeout: 5 * time.Second}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.configureCephTimeouts(conn); err != nil {
		t.Fatal(err)
	}
	for _, option := range []struct {
		name     string
		min, max float64
	}{
		{"client_mount_timeout", 0, 1},
		{"rados_mon_op_timeout", 1, 10},
		{"rados_osd_op_timeout", 1, 10},
	} {
		value, err := conn.GetConfigOption(option.name)
		if err != nil {
			t.Fatal(err)
		}
		seconds, err := strconv.ParseFloat(value, 64)
		if err != nil || seconds <= option.min || seconds > option.max {
			t.Errorf("native %s=%q; want timeout in (%g, %g] seconds", option.name, value, option.min, option.max)
		}
	}
}

func TestRBDUnreachableClusterFailsInitialization(t *testing.T) {
	config := filepath.Join(t.TempDir(), "ceph.conf")
	if err := os.WriteFile(config, []byte("[global]\nmon_host = 127.0.0.1:1\nauth_client_required = none\n"), 0600); err != nil {
		t.Fatal(err)
	}
	c := &CephClient{mode: "rbd", pool: "volumes", confFile: config, timeout: time.Second}
	started := time.Now()
	if err := c.initCephConnection(); err == nil {
		_ = c.Close()
		t.Fatal("initialization succeeded against an unreachable monitor")
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Errorf("initialization took %s; native connection timeout was not applied", elapsed)
	}
	if c.conn != nil || c.ioctx != nil {
		t.Fatal("failed initialization published native handles")
	}
}

func TestRBDConcurrentCloseAndReads(t *testing.T) {
	conn, err := rados.NewConn()
	if err != nil {
		t.Fatal(err)
	}
	c := &CephClient{mode: "rbd", conn: conn}
	var wg sync.WaitGroup
	for range 10 {
		wg.Go(func() {
			for range 20 {
				if err := c.Health(context.Background()); err == nil {
					t.Error("health succeeded on an unconnected or closed client")
				}
			}
		})
		wg.Go(func() {
			if err := c.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestRBDClosingClientRejectsNewCallsWithoutWaiting(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("canceled=%t", canceled), func(t *testing.T) {
			c := &CephClient{mode: "rbd"}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if canceled {
				cancel()
			}
			// Hold the lifecycle write lock as initialization or Close would.
			c.mu.Lock()
			result := make(chan error, 1)
			go func() { _, err := c.GetVolumeSize(ctx, "volume"); result <- err }()
			select {
			case err := <-result:
				c.mu.Unlock()
				if err == nil {
					t.Fatal("operation succeeded while native handles were unavailable")
				}
				if canceled && !errors.Is(err, context.Canceled) {
					t.Fatalf("error=%v; want context.Canceled", err)
				}
			case <-time.After(500 * time.Millisecond):
				c.mu.Unlock()
				<-result
				t.Fatal("operation waited behind the lifecycle writer instead of failing promptly")
			}
		})
	}
}
