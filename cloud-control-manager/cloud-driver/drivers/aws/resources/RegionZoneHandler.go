package resources

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	awsv2 "github.com/aws/aws-sdk-go-v2/aws"
	ec2v2 "github.com/aws/aws-sdk-go-v2/service/ec2"
	typesv2 "github.com/aws/aws-sdk-go-v2/service/ec2/types"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

const regionZoneHTTPTimeout = 10 * time.Second

type AwsRegionZoneHandler struct {
	Region idrv.RegionInfo
	Client *ec2v2.Client
}

// orgRegionList and orgZoneList keep the top-level JSON shape of the v1 outputs.
type orgRegionList struct {
	Regions []typesv2.Region
}

type orgZoneList struct {
	AvailabilityZones []typesv2.AvailabilityZone
}

// newRegionZoneEC2Client returns a client for one region, copied from the connection's client
// (credentials and CALL_COUNT included), with a short timeout and no retries,
// so that a slow or unreachable region does not hold up the whole list.
func (regionZoneHandler *AwsRegionZoneHandler) newRegionZoneEC2Client(regionName string) *ec2v2.Client {
	return ec2v2.New(regionZoneHandler.Client.Options(), func(o *ec2v2.Options) {
		o.Region = regionName
		o.HTTPClient = &http.Client{Timeout: regionZoneHTTPTimeout}
		o.Retryer = awsv2.NopRetryer{}
	})
}

// describeRegions lists the regions enabled for the account, or every region when allRegions is true.
func (regionZoneHandler *AwsRegionZoneHandler) describeRegions(allRegions bool, regionName string) ([]typesv2.Region, error) {
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		ResourceType: call.REGIONZONE,
		CloudOSAPI:   "DescribeRegions()",
	}

	input := &ec2v2.DescribeRegionsInput{}
	if allRegions {
		input.AllRegions = awsv2.Bool(true)
	}
	if regionName != "" {
		input.RegionNames = []string{regionName}
	}

	callLogStart := call.Start()
	resp, err := regionZoneHandler.Client.DescribeRegions(context.TODO(), input)
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		cblogger.Error(err)
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))
	return resp.Regions, nil
}

func (regionZoneHandler *AwsRegionZoneHandler) describeAvailabilityZones(regionName string) ([]typesv2.AvailabilityZone, error) {
	callogger := call.GetLogger("HISCALL")
	callLogInfo := call.CLOUDLOGSCHEMA{
		CloudOS:      call.AWS,
		RegionZone:   regionName,
		ResourceType: call.REGIONZONE,
		CloudOSAPI:   "DescribeAvailabilityZones()",
	}

	// An empty input is used: setting AllAvailabilityZones (opt-in) caused a credential error
	client := regionZoneHandler.newRegionZoneEC2Client(regionName)
	callLogStart := call.Start()
	resp, err := client.DescribeAvailabilityZones(context.TODO(), &ec2v2.DescribeAvailabilityZonesInput{})
	callLogInfo.ElapsedTime = call.Elapsed(callLogStart)
	if err != nil {
		callLogInfo.ErrorMSG = err.Error()
		callogger.Error(call.String(callLogInfo))
		return nil, err
	}
	callogger.Info(call.String(callLogInfo))
	return resp.AvailabilityZones, nil
}

func toRegionZoneInfo(regionName string, zones []typesv2.AvailabilityZone) irs.RegionZoneInfo {
	var zoneInfoList []irs.ZoneInfo
	for _, zone := range zones {
		zoneName := awsv2.ToString(zone.ZoneName)
		zoneInfoList = append(zoneInfoList, irs.ZoneInfo{
			Name:        zoneName,
			DisplayName: zoneName,
			Status:      GetZoneStatus(string(zone.State)),
		})
	}
	return irs.RegionZoneInfo{
		Name:        regionName,
		DisplayName: regionName,
		ZoneList:    zoneInfoList,
	}
}

func (regionZoneHandler *AwsRegionZoneHandler) ListRegionZone() ([]*irs.RegionZoneInfo, error) {
	regions, err := regionZoneHandler.describeRegions(false, "")
	if err != nil {
		return nil, err
	}

	var errlist []error
	var errlistMu sync.Mutex
	chanRegionZoneInfos := make(chan irs.RegionZoneInfo, len(regions))
	var wg sync.WaitGroup
	for _, region := range regions {
		regionName := awsv2.ToString(region.RegionName)
		wg.Add(1)
		go func(regionName string) {
			defer wg.Done()

			zones, err := regionZoneHandler.describeAvailabilityZones(regionName)
			if err != nil {
				cblogger.Infof("error on [%s]: %v", regionName, err)
				errlistMu.Lock()
				errlist = append(errlist, err)
				errlistMu.Unlock()
				return
			}
			chanRegionZoneInfos <- toRegionZoneInfo(regionName, zones)
		}(regionName)
	}
	wg.Wait()
	close(chanRegionZoneInfos)

	var regionZoneInfoList []*irs.RegionZoneInfo
	for regionZoneInfo := range chanRegionZoneInfos {
		insertRegionZoneInfo := regionZoneInfo
		regionZoneInfoList = append(regionZoneInfoList, &insertRegionZoneInfo)
	}

	if len(errlist) > 0 {
		errlistjoin := errors.Join(errlist...)
		if len(regionZoneInfoList) == 0 {
			cblogger.Error("ListRegionZone() error : ", errlistjoin)
			return nil, errlistjoin
		}
		cblogger.Warnf("ListRegionZone(): returning partial results with %d region errors: %v", len(errlist), errlistjoin)
	}

	return regionZoneInfoList, nil
}

func (regionZoneHandler *AwsRegionZoneHandler) GetRegionZone(Name string) (irs.RegionZoneInfo, error) {
	regions, err := regionZoneHandler.describeRegions(false, Name)
	if err != nil {
		return irs.RegionZoneInfo{}, err
	}

	var regionZoneInfo irs.RegionZoneInfo
	for _, region := range regions {
		regionName := awsv2.ToString(region.RegionName)
		zones, err := regionZoneHandler.describeAvailabilityZones(regionName)
		if err != nil {
			cblogger.Errorf("error on [%s]: %v", regionName, err)
			continue
		}
		regionZoneInfo = toRegionZoneInfo(regionName, zones)
	}

	return regionZoneInfo, nil
}

func (regionZoneHandler *AwsRegionZoneHandler) ListOrgRegion() (string, error) {
	regions, err := regionZoneHandler.describeRegions(true, "")
	if err != nil {
		return "", err
	}

	return ConvertJsonString(orgRegionList{Regions: regions})
}

func (regionZoneHandler *AwsRegionZoneHandler) ListOrgZone() (string, error) {
	// Zones can only be listed in regions enabled for the account.
	regions, err := regionZoneHandler.describeRegions(false, "")
	if err != nil {
		return "", err
	}

	var responseZonesList []orgZoneList
	for _, region := range regions {
		regionName := awsv2.ToString(region.RegionName)
		zones, err := regionZoneHandler.describeAvailabilityZones(regionName)
		if err != nil {
			cblogger.Errorf("DescribeAvailabilityZones err %s: %v", regionName, err)
			continue
		}
		responseZonesList = append(responseZonesList, orgZoneList{AvailabilityZones: zones})
	}

	return ConvertJsonString(responseZonesList)
}
