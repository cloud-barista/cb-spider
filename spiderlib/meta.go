package spiderlib

import (
	"context"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// ImageClient reads the CSP's public VM images. Get one with [Client.Image].
type ImageClient struct{ c *Client }

// Image returns the public image client.
func (c *Client) Image() *ImageClient { return &ImageClient{c} }

func (i *ImageClient) mk() (cres.ImageHandler, error) { return i.c.conn.CreateImageHandler() }

// List lists the public images available in the region.
func (i *ImageClient) List(ctx context.Context) ([]*ImageInfo, error) {
	return withHandler(ctx, i.mk, func(h cres.ImageHandler) ([]*ImageInfo, error) {
		list, err := h.ListImage()
		for _, info := range list {
			cres.FillImageDiskSizeGB(info)
		}
		return list, err
	})
}

// Get returns one public image.
func (i *ImageClient) Get(ctx context.Context, iid IID) (ImageInfo, error) {
	return withHandler(ctx, i.mk, func(h cres.ImageHandler) (ImageInfo, error) {
		info, err := h.GetImage(iid)
		if err == nil {
			cres.FillImageDiskSizeGB(&info)
		}
		return info, err
	})
}

// IsWindows reports whether an image is a Windows image.
func (i *ImageClient) IsWindows(ctx context.Context, iid IID) (bool, error) {
	return withHandler(ctx, i.mk, func(h cres.ImageHandler) (bool, error) { return h.CheckWindowsImage(iid) })
}

// VMSpecClient reads the CSP's VM specs (instance types). Get one with [Client.VMSpec].
type VMSpecClient struct{ c *Client }

// VMSpec returns the VM spec client.
func (c *Client) VMSpec() *VMSpecClient { return &VMSpecClient{c} }

func (s *VMSpecClient) mk() (cres.VMSpecHandler, error) { return s.c.conn.CreateVMSpecHandler() }

// List lists the VM specs available in the region.
func (s *VMSpecClient) List(ctx context.Context) ([]*VMSpecInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.VMSpecHandler) ([]*VMSpecInfo, error) {
		list, err := h.ListVMSpec()
		for _, info := range list {
			cres.FillVMSpecDiskSizeGB(info)
			cres.FillVMSpecGpuMemSizeGB(info)
		}
		return list, err
	})
}

// Get returns one VM spec by name.
func (s *VMSpecClient) Get(ctx context.Context, name string) (VMSpecInfo, error) {
	return withHandler(ctx, s.mk, func(h cres.VMSpecHandler) (VMSpecInfo, error) {
		info, err := h.GetVMSpec(name)
		if err == nil {
			cres.FillVMSpecDiskSizeGB(&info)
			cres.FillVMSpecGpuMemSizeGB(&info)
		}
		return info, err
	})
}

// ListOrg returns the CSP's original VM spec list as JSON.
func (s *VMSpecClient) ListOrg(ctx context.Context) (string, error) {
	return withHandler(ctx, s.mk, func(h cres.VMSpecHandler) (string, error) { return h.ListOrgVMSpec() })
}

// GetOrg returns the CSP's original VM spec as JSON.
func (s *VMSpecClient) GetOrg(ctx context.Context, name string) (string, error) {
	return withHandler(ctx, s.mk, func(h cres.VMSpecHandler) (string, error) { return h.GetOrgVMSpec(name) })
}

// RegionZoneClient reads the CSP's regions and zones. Get one with [Client.RegionZone].
type RegionZoneClient struct{ c *Client }

// RegionZone returns the region/zone client.
func (c *Client) RegionZone() *RegionZoneClient { return &RegionZoneClient{c} }

func (r *RegionZoneClient) mk() (cres.RegionZoneHandler, error) {
	return r.c.conn.CreateRegionZoneHandler()
}

// List lists the CSP's regions with their zones.
func (r *RegionZoneClient) List(ctx context.Context) ([]*RegionZoneInfo, error) {
	return withHandler(ctx, r.mk, func(h cres.RegionZoneHandler) ([]*RegionZoneInfo, error) { return h.ListRegionZone() })
}

// Get returns one region with its zones.
func (r *RegionZoneClient) Get(ctx context.Context, name string) (RegionZoneInfo, error) {
	return withHandler(ctx, r.mk, func(h cres.RegionZoneHandler) (RegionZoneInfo, error) { return h.GetRegionZone(name) })
}

// ListOrgRegion returns the CSP's original region list as JSON.
func (r *RegionZoneClient) ListOrgRegion(ctx context.Context) (string, error) {
	return withHandler(ctx, r.mk, func(h cres.RegionZoneHandler) (string, error) { return h.ListOrgRegion() })
}

// ListOrgZone returns the CSP's original zone list as JSON.
func (r *RegionZoneClient) ListOrgZone(ctx context.Context) (string, error) {
	return withHandler(ctx, r.mk, func(h cres.RegionZoneHandler) (string, error) { return h.ListOrgZone() })
}
