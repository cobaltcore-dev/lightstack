//go:build ceph

package storage

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/ceph/go-ceph/rbd"
)

func TestRBDLifecycleLive(t *testing.T) {
	conf := os.Getenv("LIGHTSTACK_TEST_CEPH_CONF")
	if conf == "" {
		t.Skip("set LIGHTSTACK_TEST_CEPH_CONF to exercise a live Ceph cluster")
	}
	client := NewCephClient("rbd", "volumes", conf)
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	if err := client.Health(ctx); err != nil {
		t.Fatalf("live Ceph client is unavailable: %v", err)
	}
	volume := fmt.Sprintf("live-%d", time.Now().UnixNano())
	snapshot := "roundtrip"
	t.Cleanup(func() {
		cleanup, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if err := client.DeleteSnapshot(cleanup, volume, snapshot); err != nil {
			t.Errorf("cleaning snapshot for %s: %v", volume, err)
		}
		if err := client.DeleteVolume(cleanup, volume); err != nil {
			t.Errorf("cleaning volume %s: %v", volume, err)
		}
	})
	if err := client.CreateVolume(ctx, volume, 1); err != nil {
		t.Fatal(err)
	}
	inspect := func(check func(*rbd.Image)) {
		t.Helper()
		ioctx, release, err := client.acquireRBDContext(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		image, err := rbd.OpenImage(ioctx, "volume-"+volume, "")
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := image.Close(); err != nil {
				t.Error(err)
			}
		}()
		check(image)
	}
	inspect(func(image *rbd.Image) {
		info, err := image.Stat()
		if err != nil {
			t.Fatal(err)
		}
		if info.Size != 1<<30 || info.Order != 22 || info.Obj_size != 4<<20 {
			t.Fatalf("unexpected live image layout: size=%d order=%d object_size=%d", info.Size, info.Order, info.Obj_size)
		}
		features, err := image.GetFeatures()
		if err != nil {
			t.Fatal(err)
		}
		if features&rbd.FeatureLayering == 0 {
			t.Fatalf("live image lacks layering: features=%#x", features)
		}
		t.Logf("live image %s: order=%d object_size=%d features=%#x", volume, info.Order, info.Obj_size, features)
	})
	if err := client.CreateSnapshot(ctx, volume, snapshot); err != nil {
		t.Fatal(err)
	}
	assertSnapshot := func(want bool) {
		t.Helper()
		inspect(func(image *rbd.Image) {
			snaps, err := image.GetSnapshotNames()
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, snap := range snaps {
				if snap.Name == "snap-"+snapshot {
					found = true
				}
			}
			if found != want {
				t.Fatalf("live snapshot exists=%t; want %t", found, want)
			}
		})
	}
	assertSnapshot(true)
	for range 2 {
		if err := client.DeleteSnapshot(ctx, volume, snapshot); err != nil {
			t.Fatal(err)
		}
	}
	assertSnapshot(false)
	for range 2 {
		if err := client.DeleteVolume(ctx, volume); err != nil {
			t.Fatal(err)
		}
	}
	if exists, err := client.VolumeExists(ctx, volume); err != nil || exists {
		t.Fatalf("deleted live volume exists=%t: %v", exists, err)
	}
}
