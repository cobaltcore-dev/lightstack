//go:build ceph
// +build ceph

package storage

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ceph/go-ceph/rados"
	"github.com/ceph/go-ceph/rbd"
)

// rbdObjectOrder is the RADOS object order for a new image: 22 means 4 MiB
// objects, Ceph's default.
const rbdObjectOrder = 22

// Snapshot metadata work can legitimately take longer than connection setup.
// Keep monitor and disk operations bounded without cutting them off after one second.
const rbdOperationTimeout = 10 * time.Second

// radosConn returns the connection set by initCephConnection. The fields are
// typed `any` so the package builds without the ceph tag; this file is the only
// place that knows the concrete types.
func (c *CephClient) radosConn() (*rados.Conn, bool) {
	conn, ok := c.conn.(*rados.Conn)
	return conn, ok && conn != nil
}

// radosIOContext returns the pool IO context set by initCephConnection.
func (c *CephClient) radosIOContext() (*rados.IOContext, bool) {
	ioctx, ok := c.ioctx.(*rados.IOContext)
	return ioctx, ok && ioctx != nil
}

// acquireRBDReadLock rejects calls during initialization or shutdown without waiting
// behind a lifecycle writer. Cancellation is checked before attempting the lock.
func (c *CephClient) acquireRBDReadLock(ctx context.Context) (func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !c.mu.TryRLock() {
		return nil, errors.New("ceph client is closing or initializing")
	}
	if err := ctx.Err(); err != nil {
		c.mu.RUnlock()
		return nil, err
	}
	return c.mu.RUnlock, nil
}

// acquireRBDContext keeps the native IO context alive through the caller's operation.
func (c *CephClient) acquireRBDContext(ctx context.Context) (*rados.IOContext, func(), error) {
	release, err := c.acquireRBDReadLock(ctx)
	if err != nil {
		return nil, nil, err
	}
	ioctx, ok := c.radosIOContext()
	if !ok {
		release()
		return nil, nil, errors.New("ceph connection not initialized")
	}
	return ioctx, release, nil
}

// configureCephTimeouts bounds synchronous native calls; returning from a Go timeout
// goroutine would leave the C operation running and able to create untracked backing.
func (c *CephClient) configureCephTimeouts(conn *rados.Conn) error {
	timeout := c.timeout
	if timeout <= 0 || timeout > time.Second {
		timeout = time.Second
	}
	for _, option := range []struct {
		name    string
		timeout time.Duration
	}{
		{"client_mount_timeout", timeout},
		{"rados_mon_op_timeout", rbdOperationTimeout},
		{"rados_osd_op_timeout", rbdOperationTimeout},
	} {
		if err := conn.SetConfigOption(option.name, fmt.Sprintf("%g", option.timeout.Seconds())); err != nil {
			return fmt.Errorf("failed to configure Ceph timeout %s: %w", option.name, err)
		}
	}
	return nil
}

// initCephConnection initializes connection to Ceph cluster (build tag: ceph)
func (c *CephClient) initCephConnection() (err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	conn, err := rados.NewConn()
	if err != nil {
		return fmt.Errorf("failed to create RADOS connection: %w", err)
	}
	// Every failed initialization after allocation releases the native connection.
	defer func() {
		if err != nil {
			conn.Shutdown()
		}
	}()

	// Read config file
	if err = conn.ReadConfigFile(c.confFile); err != nil {
		return fmt.Errorf("failed to read Ceph config file %s: %w", c.confFile, err)
	}

	if err = c.configureCephTimeouts(conn); err != nil {
		return err
	}

	// Connect to cluster
	if err = conn.Connect(); err != nil {
		return fmt.Errorf("failed to connect to Ceph cluster: %w", err)
	}

	// Open IO context for pool
	ioctx, err := conn.OpenIOContext(c.pool)
	if err != nil {
		return fmt.Errorf("failed to open pool %s: %w", c.pool, err)
	}

	c.conn = conn
	c.ioctx = ioctx
	return nil
}

// Close closes Ceph connection (build tag: ceph)
func (c *CephClient) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ioctx, ok := c.radosIOContext(); ok {
		ioctx.Destroy()
	}
	if conn, ok := c.radosConn(); ok {
		conn.Shutdown()
	}
	c.ioctx = nil
	c.conn = nil
	return nil
}

// createVolumeRBD creates an RBD volume (build tag: ceph)
func (c *CephClient) createVolumeRBD(ctx context.Context, volumeID string, sizeGB int) error {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return err
	}
	defer release()

	imageName := "volume-" + volumeID
	sizeBytes := uint64(sizeGB) * 1024 * 1024 * 1024

	// Create RBD image. Create's fourth parameter is the object order and the
	// variadic arguments are the feature bits.
	_, err = rbd.Create(ioctx, imageName, sizeBytes, rbdObjectOrder, rbd.FeatureLayering)
	if err != nil {
		return fmt.Errorf("failed to create RBD image %s: %w", imageName, err)
	}

	return nil
}

// deleteVolumeRBD deletes an actual RBD volume (build tag: ceph)
func (c *CephClient) deleteVolumeRBD(ctx context.Context, volumeID string) error {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return err
	}
	defer release()

	imageName := "volume-" + volumeID

	// Remove RBD image. A missing image is already deleted, not an error: the startup
	// sweep reclaims a backing it may have already removed once, and a retried delete
	// would otherwise 503 forever on a row whose image is gone (upstream's RBD driver
	// treats ErrNotFound the same way).
	err = rbd.RemoveImage(ioctx, imageName)
	if err != nil && !errors.Is(err, rbd.ErrNotFound) {
		return fmt.Errorf("failed to remove RBD image %s: %w", imageName, err)
	}

	return nil
}

// volumeExistsRBD checks if an actual RBD volume exists (build tag: ceph)
func (c *CephClient) volumeExistsRBD(ctx context.Context, volumeID string) (bool, error) {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return false, err
	}
	defer release()

	imageName := "volume-" + volumeID

	// List images and check if our image exists
	imageNames, err := rbd.GetImageNames(ioctx)
	if err != nil {
		return false, fmt.Errorf("failed to list RBD images: %w", err)
	}

	for _, name := range imageNames {
		if name == imageName {
			return true, nil
		}
	}

	return false, nil
}

// CreateSnapshot creates a snapshot of a volume (build tag: ceph)
func (c *CephClient) CreateSnapshotRBD(ctx context.Context, volumeID, snapshotID string) error {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return err
	}
	defer release()

	imageName := "volume-" + volumeID
	snapName := "snap-" + snapshotID

	// Open RBD image
	image, err := rbd.OpenImage(ioctx, imageName, "")
	if err != nil {
		return fmt.Errorf("failed to open RBD image %s: %w", imageName, err)
	}
	defer image.Close()

	// Create snapshot. The snapshot is owned by the image, so closing the image
	// releases it; Snapshot has no Release/Close of its own.
	if _, err := image.CreateSnapshot(snapName); err != nil {
		return fmt.Errorf("failed to create snapshot %s: %w", snapName, err)
	}

	return nil
}

// DeleteSnapshot deletes a snapshot (build tag: ceph)
func (c *CephClient) DeleteSnapshotRBD(ctx context.Context, volumeID, snapshotID string) error {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return err
	}
	defer release()

	imageName := "volume-" + volumeID
	snapName := "snap-" + snapshotID

	// A missing image or snapshot is already deleted (as for a volume above): the sweep
	// may reclaim a backing twice, and a retried delete must not 503 on an absent one.
	image, err := rbd.OpenImage(ioctx, imageName, "")
	if err != nil {
		if errors.Is(err, rbd.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("failed to open RBD image %s: %w", imageName, err)
	}
	defer image.Close()

	// Get snapshot
	snapshot := image.GetSnapshot(snapName)

	// Remove snapshot
	err = snapshot.Remove()
	if err != nil && !errors.Is(err, rbd.ErrNotFound) {
		return fmt.Errorf("failed to remove snapshot %s: %w", snapName, err)
	}

	return nil
}

// GetVolumeSizeRBD gets the size of a volume (build tag: ceph)
func (c *CephClient) GetVolumeSizeRBD(ctx context.Context, volumeID string) (int, error) {
	ioctx, release, err := c.acquireRBDContext(ctx)
	if err != nil {
		return 0, err
	}
	defer release()

	imageName := "volume-" + volumeID

	// Open RBD image
	image, err := rbd.OpenImage(ioctx, imageName, "")
	if err != nil {
		return 0, fmt.Errorf("failed to open RBD image %s: %w", imageName, err)
	}
	defer image.Close()

	// Get image size
	size, err := image.GetSize()
	if err != nil {
		return 0, fmt.Errorf("failed to get image size: %w", err)
	}

	// Convert bytes to GB
	sizeGB := int(size / (1024 * 1024 * 1024))
	return sizeGB, nil
}

// HealthRBD checks if Ceph cluster is accessible (build tag: ceph)
func (c *CephClient) HealthRBD(ctx context.Context) error {
	release, err := c.acquireRBDReadLock(ctx)
	if err != nil {
		return err
	}
	defer release()
	conn, ok := c.radosConn()
	if !ok {
		return errors.New("ceph connection not initialized")
	}

	// Query the connected cluster rather than pinging an unspecified monitor.
	if _, err := conn.GetClusterStats(); err != nil {
		return fmt.Errorf("ceph cluster health check failed: %w", err)
	}

	return nil
}
