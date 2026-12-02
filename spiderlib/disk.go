package spiderlib

import (
	"context"

	icon "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/connect"
	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// DiskClient manages block storage disks. Disks are zone-level resources: get a client
// for the default zone with [Client.Disk] or for another zone with [Client.DiskInZone].
type DiskClient struct {
	c    *Client
	zone string // empty: the client's default zone
}

// Disk returns the disk client for the client's default zone.
func (c *Client) Disk() *DiskClient { return &DiskClient{c: c} }

// DiskInZone returns a disk client for the given zone of the client's region.
func (c *Client) DiskInZone(zone string) *DiskClient { return &DiskClient{c: c, zone: zone} }

func (d *DiskClient) mkFor(ctx context.Context) (func() (cres.DiskHandler, error), error) {
	conn := d.c.conn
	if d.zone != "" {
		zc, err := d.c.connectZone(ctx, d.zone)
		if err != nil {
			return nil, err
		}
		conn = zc
	}
	return func() (cres.DiskHandler, error) { return createDiskHandler(conn) }, nil
}

func createDiskHandler(conn icon.CloudConnection) (cres.DiskHandler, error) {
	return conn.CreateDiskHandler()
}

func diskDo[T any](ctx context.Context, d *DiskClient, f func(cres.DiskHandler) (T, error)) (T, error) {
	mk, err := d.mkFor(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	return withHandler(ctx, mk, f)
}

// Create creates a disk (req: IId.NameId, DiskType, DiskSize).
func (d *DiskClient) Create(ctx context.Context, req DiskInfo) (DiskInfo, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (DiskInfo, error) { return h.CreateDisk(req) })
}

// List lists every disk visible in the region.
func (d *DiskClient) List(ctx context.Context) ([]*DiskInfo, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) ([]*DiskInfo, error) { return h.ListDisk() })
}

// ListIID lists the IIDs of every disk visible in the region.
func (d *DiskClient) ListIID(ctx context.Context) ([]*IID, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) ([]*IID, error) { return h.ListIID() })
}

// Get returns one disk.
func (d *DiskClient) Get(ctx context.Context, iid IID) (DiskInfo, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (DiskInfo, error) { return h.GetDisk(iid) })
}

// ChangeSize changes the size of a disk (in GB, as a string).
func (d *DiskClient) ChangeSize(ctx context.Context, iid IID, size string) (bool, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (bool, error) { return h.ChangeDiskSize(iid, size) })
}

// Delete deletes a disk.
func (d *DiskClient) Delete(ctx context.Context, iid IID) (bool, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (bool, error) { return h.DeleteDisk(iid) })
}

// Attach attaches a disk to a VM.
func (d *DiskClient) Attach(ctx context.Context, disk IID, vm IID) (DiskInfo, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (DiskInfo, error) { return h.AttachDisk(disk, vm) })
}

// Detach detaches a disk from a VM.
func (d *DiskClient) Detach(ctx context.Context, disk IID, vm IID) (bool, error) {
	return diskDo(ctx, d, func(h cres.DiskHandler) (bool, error) { return h.DetachDisk(disk, vm) })
}
