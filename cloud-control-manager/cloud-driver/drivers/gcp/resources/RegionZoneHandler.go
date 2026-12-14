package resources

import (
	"context"
	"errors"
	"sync"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	compute "google.golang.org/api/compute/v1"
)

type GCPRegionZoneHandler struct {
	Region     idrv.RegionInfo
	Ctx        context.Context
	Client     *compute.Service
	Credential idrv.CredentialInfo
}

// GetRegionZone implements resources.RegionZoneHandler.
// Fetch a single region with the get API (regions.list with a name filter would also work)
func (regionZoneHandler *GCPRegionZoneHandler) GetRegionZone(regionName string) (irs.RegionZoneInfo, error) {
	var regionZoneInfo irs.RegionZoneInfo
	projectID := regionZoneHandler.Credential.ProjectID

	resp, err := GetRegion(regionZoneHandler.Client, projectID, regionName)
	if err != nil {
		cblogger.Error(err)
		return regionZoneInfo, err
	}
	regionZoneInfo.Name = resp.Name
	regionZoneInfo.DisplayName = resp.Name

	// keyValueList removed: https://github.com/cloud-barista/cb-spider/issues/930#issuecomment-1734817828

	// ZoneList
	var zoneInfoList []irs.ZoneInfo
	resultZones, err := GetZoneListByRegion(regionZoneHandler.Client, projectID, resp.SelfLink)
	if err != nil {
		// failed to get ZoneInfo by region
		cblogger.Error(err)
	} else {
		if resultZones != nil && resultZones.Items != nil {
			for _, zone := range resultZones.Items {
				zoneInfo := irs.ZoneInfo{}
				zoneInfo.Name = zone.Name
				zoneInfo.DisplayName = zone.Name
				zoneInfo.Status = GetZoneStatus(zone.Status)

				// keyValueList removed: https://github.com/cloud-barista/cb-spider/issues/930#issuecomment-1734817828

				zoneInfoList = append(zoneInfoList, zoneInfo)
				// set zone keyvalue list
			}
			regionZoneInfo.ZoneList = zoneInfoList
		}
	}

	// set region keyvalue list

	return regionZoneInfo, nil
}

// required Compute Engine IAM ROLE : compute.regions.list
func (regionZoneHandler *GCPRegionZoneHandler) ListRegionZone() ([]*irs.RegionZoneInfo, error) {
	projectID := regionZoneHandler.Credential.ProjectID
	resp, err := ListRegion(regionZoneHandler.Client, projectID)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}
	if resp == nil {
		return nil, errors.New("Not Found : Region Zone information not found")
	}

	chanRegionZoneInfos := make(chan irs.RegionZoneInfo, len(resp.Items))
	var wg sync.WaitGroup

	var errlist []error

	for _, item := range resp.Items {
		wg.Add(1)
		go func(item *compute.Region) {
			defer wg.Done()

			// ZoneList
			var zoneInfoList []irs.ZoneInfo
			resultZones, err := GetZoneListByRegion(regionZoneHandler.Client, projectID, item.SelfLink)
			if err != nil {
				// failed to get ZoneInfo by region
				cblogger.Error("DescribeZone failed ", err.Error())
				errlist = append(errlist, err)
				return
			}
			for _, zone := range resultZones.Items {

				zoneInfo := irs.ZoneInfo{}
				zoneInfo.Name = zone.Name
				zoneInfo.DisplayName = zone.Name
				zoneInfo.Status = GetZoneStatus(zone.Status)

				// keyValueList removed: https://github.com/cloud-barista/cb-spider/issues/930#issuecomment-1734817828

				zoneInfoList = append(zoneInfoList, zoneInfo)
			}

			// keyValueList removed: https://github.com/cloud-barista/cb-spider/issues/930#issuecomment-1734817828
			info := irs.RegionZoneInfo{}
			info.Name = item.Name
			info.DisplayName = item.Name
			info.ZoneList = zoneInfoList
			chanRegionZoneInfos <- info
		}(item)
	}
	// set keyvalue list

	wg.Wait()
	close(chanRegionZoneInfos)

	var regionZoneInfoList []*irs.RegionZoneInfo
	for regionZoneInfo := range chanRegionZoneInfos {
		insertRegionZoneInfo := regionZoneInfo
		regionZoneInfoList = append(regionZoneInfoList, &insertRegionZoneInfo)
	}

	if len(errlist) > 0 {
		errlistjoin := errors.Join(errlist...)
		cblogger.Error("ListRegionZone() error : ", errlistjoin)
		return regionZoneInfoList, errlistjoin
	}

	return regionZoneInfoList, nil
}
func (regionZoneHandler *GCPRegionZoneHandler) ListOrgRegion() (string, error) {

	projectID := regionZoneHandler.Credential.ProjectID

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   regionZoneHandler.Region.Zone,
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()
	resp, err := regionZoneHandler.Client.Regions.List(projectID).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))
	j, _ := resp.MarshalJSON()

	return string(j), err
}
func (regionZoneHandler *GCPRegionZoneHandler) ListOrgZone() (string, error) {
	projectID := regionZoneHandler.Credential.ProjectID

	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.GCP,
		RegionZone:   regionZoneHandler.Region.Zone,
		ResourceType: call.REGIONZONE,
		ResourceName: "",
		CloudOSAPI:   "List()",
		ElapsedTime:  "",
		ErrorMSG:     "",
	}
	callLogStart := call.Start()

	resp, err := regionZoneHandler.Client.Zones.List(projectID).Do()
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)

	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Info(call.String(callLogInfo))
		cblogger.Error(err)
		return "", err
	}
	callogger.Info(call.String(callLogInfo))
	j, _ := resp.MarshalJSON()

	return string(j), err
}
