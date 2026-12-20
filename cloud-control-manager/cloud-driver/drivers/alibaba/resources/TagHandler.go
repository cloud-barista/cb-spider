package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	cs "github.com/alibabacloud-go/cs-20151215/v4/client" // cs  : container service
	"github.com/aliyun/alibaba-cloud-sdk-go/services/ecs" // ecs : elastic compute service
	"github.com/aliyun/alibaba-cloud-sdk-go/services/nas" // nas : network attached storage
	"github.com/aliyun/alibaba-cloud-sdk-go/services/rds"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/slb"
	"github.com/aliyun/alibaba-cloud-sdk-go/services/vpc"

	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type AlibabaTagHandler struct {
	Region    idrv.RegionInfo
	Client    *ecs.Client
	CsClient  *cs.Client
	VpcClient *vpc.Client
	SlbClient *slb.Client
	NasClient *nas.Client
	RDSClient *rds.Client
}

type AliTagResponse struct {
	RequestId  string `json:"RequestId"`
	PageSize   int    `json:"PageSize"`
	PageNumber int    `json:"PageNumber"`
	TotalCount int    `json:"TotalCount"`
	AliTags    struct {
		AliTag []AliTag `json:"Tag"`
	} `json:"Tags"`
}

type AliTag struct {
	TagKey            string               `json:"TagKey"`
	TagValue          string               `json:"TagValue"`
	ResourceTypeCount AliResourceTypeCount `json:"ResourceTypeCount"`
}

type AliTagResource struct {
	RegionId     string `json:"RegionId" xml:"RegionId"`
	ResourceType string `json:"ResourceType" xml:"ResourceType"`
	ResourceId   string `json:"ResourceId" xml:"ResourceId"`
	TagKey       string `json:"TagKey" xml:"TagKey"`
	TagValue     string `json:"TagValue" xml:"TagValue"`
}
type AliTagResources struct {
	Resources []AliTagResource `json:"Resource" xml:"Resource"`
}
type AliTagResourcesResponse struct {
	RequestId       string          `json:"RequestId" xml:"RequestId"`
	PageSize        int             `json:"PageSize" xml:"PageSize"`
	PageNumber      int             `json:"PageNumber" xml:"PageNumber"`
	TotalCount      int             `json:"TotalCount" xml:"TotalCount"`
	AliTagResources AliTagResources `json:"Resources" xml:"Resources"`

	// AliTagResources AliTagResources `json:"Resources" xml:"Resources"`
}

type AliResourceTypeCount struct {
	Instance         int `json:"Instance"`
	Image            int `json:"Image"`
	Ddh              int `json:"Ddh"`
	SnapshotPolicy   int `json:"SnapshotPolicy"`
	Snapshot         int `json:"Snapshot"`
	ReservedInstance int `json:"ReservedInstance"`
	LaunchTemplate   int `json:"LaunchTemplate"`
	Eni              int `json:"Eni"`
	Disk             int `json:"Disk"`
	KeyPair          int `json:"KeyPair"`
	Volume           int `json:"Volume"`
}

type DescribeTagsResponse struct {
	RequestId  string                 `json:"RequestId" xml:"RequestId"`
	TotalCount int                    `json:"TotalCount" xml:"TotalCount"`
	PageSize   int                    `json:"PageSize" xml:"PageSize"`
	PageNumber int                    `json:"PageNumber" xml:"PageNumber"`
	Tags       ecs.TagsInDescribeTags `json:"Tags" xml:"Tags"`
}
type VSwitchIds struct {
	VSwitchId []string `json:"VSwitchId"`
}

type SecondaryCidrBlocks struct {
	SecondaryCidrBlock []string `json:"SecondaryCidrBlock"`
}

type RouterTableIds struct {
	RouterTableIds []string `json:"RouterTableIds"`
}

type UserCidrs struct {
	UserCidr []string `json:"UserCidr"`
}

type NatGatewayIds struct {
	NatGatewayIds []string `json:"NatGatewayIds"`
}

type Vpc struct {
	Status              string              `json:"Status"`
	IsDefault           bool                `json:"IsDefault"`
	CenStatus           string              `json:"CenStatus"`
	Description         string              `json:"Description"`
	ResourceGroupId     string              `json:"ResourceGroupId"`
	VSwitchIds          VSwitchIds          `json:"VSwitchIds"`
	SecondaryCidrBlocks SecondaryCidrBlocks `json:"SecondaryCidrBlocks"`
	CidrBlock           string              `json:"CidrBlock"`
	RouterTableIds      RouterTableIds      `json:"RouterTableIds"`
	UserCidrs           UserCidrs           `json:"UserCidrs"`
	NetworkAclNum       int                 `json:"NetworkAclNum"`
	AdvancedResource    bool                `json:"AdvancedResource"`
	VRouterId           string              `json:"VRouterId"`
	NatGatewayIds       NatGatewayIds       `json:"NatGatewayIds"`
	VpcId               string              `json:"VpcId"`
	OwnerId             int64               `json:"OwnerId"`
	CreationTime        string              `json:"CreationTime"`
	VpcName             string              `json:"VpcName"`
	EnabledIpv6         bool                `json:"EnabledIpv6"`
	RegionId            string              `json:"RegionId"`
	Ipv6CidrBlock       string              `json:"Ipv6CidrBlock"`
	Tags                Tags                `json:"Tags"`
}

type Vpcs struct {
	Vpc []Vpc `json:"Vpc"`
}

type DescribeVpcsResponse struct {
	TotalCount int    `json:"TotalCount"`
	PageSize   int    `json:"PageSize"`
	RequestId  string `json:"RequestId"`
	PageNumber int    `json:"PageNumber"`
	Vpcs       Vpcs   `json:"Vpcs"`
}

type Tag struct {
	Value string `json:"Value"`
	Key   string `json:"Key"`
}

type Tags struct {
	Tag []Tag `json:"Tag"`
}

type RouteTable struct {
	RouteTableId   string `json:"RouteTableId"`
	RouteTableType string `json:"RouteTableType"`
}

type VSwitch struct {
	Status                  string     `json:"Status"`
	IsDefault               bool       `json:"IsDefault"`
	Description             string     `json:"Description"`
	ResourceGroupId         string     `json:"ResourceGroupId"`
	ZoneId                  string     `json:"ZoneId"`
	NetworkAclId            string     `json:"NetworkAclId"`
	AvailableIpAddressCount int        `json:"AvailableIpAddressCount"`
	VSwitchId               string     `json:"VSwitchId"`
	CidrBlock               string     `json:"CidrBlock"`
	RouteTable              RouteTable `json:"RouteTable"`
	VpcId                   string     `json:"VpcId"`
	OwnerId                 int64      `json:"OwnerId"`
	CreationTime            string     `json:"CreationTime"`
	VSwitchName             string     `json:"VSwitchName"`
	Ipv6CidrBlock           string     `json:"Ipv6CidrBlock"`
	Tags                    Tags       `json:"Tags"`
	ShareType               string     `json:"ShareType"`
}

type VSwitches struct {
	VSwitch []VSwitch `json:"VSwitch"`
}
type DescribeVSwitchesResponse struct {
	TotalCount int       `json:"TotalCount"`
	PageSize   int       `json:"PageSize"`
	RequestId  string    `json:"RequestId"`
	PageNumber int       `json:"PageNumber"`
	VSwitches  VSwitches `json:"VSwitches"`
}

/*
* Tags and ResourceGroup live under ECS Instances.
AddTag(resType RSType, resIID IID, tag KeyValue) (KeyValue, error)
*/
func (tagHandler *AlibabaTagHandler) AddTag(resType irs.RSType, resIID irs.IID, tag irs.KeyValue) (irs.KeyValue, error) {

	cblogger.Info("Start AddTag : ", tag)

	// Check that the resource type is supported
	alibabaResourceType, err := GetAlibabaResourceType(resType)
	if err != nil {
		//return tagInfo, err
		return tag, err
	}
	cblogger.Debug(alibabaResourceType)
	alibabaApiType, err := GetAliTargetApi(resType)
	if err != nil {
		return tag, err
	}

	switch alibabaApiType {
	case "ecs":
		// queryParams := map[string]string{}
		// queryParams["RegionId"] = regionID
		// queryParams["ResourceType"] = alibabaResourceType
		// queryParams["ResourceId"] = resIID.SystemId
		// queryParams["Tag.1.Key"] = tag.Key
		// queryParams["Tag.1.Value"] = tag.Value

		response, err := AddEcsTags(tagHandler.Client, tagHandler.Region, resType, resIID, tag)
		if err != nil {
			return tag, err
		}
		cblogger.Debug("AddEcsTags response", response)

		// On success return the tag
	case "cs":
		response, err := aliAddCsTag(tagHandler.CsClient, tagHandler.Region, resType, resIID, tag)
		if err != nil {
			return tag, err
		}
		cblogger.Debug("AddCsTags response", response)

	case "slb":

		response, err := aliAddSlbTag(tagHandler.SlbClient, tagHandler.Region, resType, resIID, tag)
		if err != nil {
			return tag, err
		}
		cblogger.Debug("AddNlbTags response", response)

	case "nas":
		if tagHandler.NasClient == nil {
			cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
			return tag, errors.New("NAS client is not initialized - programming error")
		}
		response, err := aliAddNasTag(tagHandler.NasClient, tagHandler.Region, resType, resIID, tag)
		if err != nil {
			// NAS tag API not supported: only warn and treat as success
			if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
				cblogger.Warnf("NAS tag API not supported in this region: %v", err)
				return tag, nil
			}
			return tag, err
		}
		cblogger.Debug("AddNasTags response", response)

	case "rds":
		if tagHandler.RDSClient == nil {
			return tag, errors.New("RDS client is not initialized")
		}
		if err := aliRDSAddTag(tagHandler.RDSClient, tagHandler.Region, resIID, tag); err != nil {
			return tag, err
		}

	}

	// The request Tag is returned as is, so no lookup is needed
	return tag, nil
}

/*
*
List tags.
ListTag(resType RSType, resIID IID) ([]KeyValue, error)
*/
func (tagHandler *AlibabaTagHandler) ListTag(resType irs.RSType, resIID irs.IID) ([]irs.KeyValue, error) {
	hiscallInfo := GetCallLogScheme(tagHandler.Region, call.TAG, "TAG", "ListTag()")

	var tagInfoList []irs.KeyValue

	alibabaApiType, err := GetAliTargetApi(resType)
	if err != nil {
		return tagInfoList, err
	}

	switch alibabaApiType {
	case "ecs":
		response, err := DescribeDescribeEcsTags(tagHandler.Client, tagHandler.Region, resType, resIID, "")

		if err != nil {
			cblogger.Error(err.Error())
			LoggingError(hiscallInfo, err)
		}
		cblogger.Debug(response)

		resTags := ecs.DescribeTagsResponse{}

		tagResponseStr := response.GetHttpContentString()
		err = json.Unmarshal([]byte(tagResponseStr), &resTags)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfoList, nil
		}

		cblogger.Debug("resTags ", resTags)

		for _, aliTag := range resTags.Tags.Tag {
			cblogger.Debug("aliTag ", aliTag)

			aTagInfo := irs.KeyValue{Key: aliTag.TagKey, Value: aliTag.TagValue}
			cblogger.Debug("tagInfo ", aTagInfo)
			tagInfoList = append(tagInfoList, aTagInfo)
		}
	case "cs":
		response, err := aliCsListTag(tagHandler.CsClient, tagHandler.Region, resType, resIID)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfoList, nil
		}
		cblogger.Debug("aliCsListTag ", response)

		resTagResources := AliTagResourcesResponse{}

		cblogger.Debug("resTagResources ", resTagResources)

		for _, aliTagResource := range response.TagResource {
			cblogger.Debug("aliTagResource ", aliTagResource)

			aTagInfo := irs.KeyValue{Key: *aliTagResource.TagKey, Value: *aliTagResource.TagValue}
			cblogger.Debug("tagInfo ", aTagInfo)
			tagInfoList = append(tagInfoList, aTagInfo)
		}

	case "nas":
		if tagHandler.NasClient == nil {
			cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
			return tagInfoList, errors.New("NAS client is not initialized - programming error")
		}
		response, err := aliNasListTag(tagHandler.NasClient, tagHandler.Region, resType, resIID)
		if err != nil {
			// NAS tag API not supported: only warn and return an empty result
			if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
				cblogger.Warnf("NAS tag API not supported in this region: %v", err)
				return tagInfoList, nil
			}
			cblogger.Error(err.Error())
			return tagInfoList, nil
		}
		cblogger.Debug("aliNasListTag ", response)

		// Extract tag info from the NAS tag response
		for _, nasTag := range response.TagResources.TagResource {
			aTagInfo := irs.KeyValue{Key: nasTag.TagKey, Value: nasTag.TagValue}
			cblogger.Debug("tagInfo ", aTagInfo)
			tagInfoList = append(tagInfoList, aTagInfo)
		}
	case "rds":
		if tagHandler.RDSClient == nil {
			return tagInfoList, errors.New("RDS client is not initialized")
		}
		rdsTags, err := aliRDSListTag(tagHandler.RDSClient, tagHandler.Region, resIID)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfoList, nil
		}
		tagInfoList = append(tagInfoList, rdsTags...)
	}

	return tagInfoList, nil
}

// GetTag returns an empty KeyValue and nil when the key is not set, and an error when the
// lookup itself fails, so callers such as AddTag can tell the two apart.
func (tagHandler *AlibabaTagHandler) GetTag(resType irs.RSType, resIID irs.IID, key string) (irs.KeyValue, error) {
	hiscallInfo := GetCallLogScheme(tagHandler.Region, call.TAG, resIID.NameId, "GetTag()")

	tagInfo := irs.KeyValue{}

	alibabaApiType, err := GetAliTargetApi(resType)
	if err != nil {
		return tagInfo, err
	}

	switch alibabaApiType {
	case "ecs":
		response, err := DescribeDescribeEcsTags(tagHandler.Client, tagHandler.Region, resType, resIID, key)

		if err != nil {
			cblogger.Error(err.Error())
			LoggingError(hiscallInfo, err)
			return tagInfo, err
		}
		cblogger.Debug(response.GetHttpContentString())

		resTags := ecs.DescribeTagsResponse{}
		tagResponseStr := response.GetHttpContentString()
		err = json.Unmarshal([]byte(tagResponseStr), &resTags)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfo, err
		}

		// extract Tag
		for _, aliTag := range resTags.Tags.Tag {
			tagInfo = irs.KeyValue{Key: aliTag.TagKey, Value: aliTag.TagValue}
		}
	case "cs": // cs : container service
		response, err := aliCsTag(tagHandler.CsClient, tagHandler.Region, resType, resIID, key)
		//response, err := aliCsListTag(tagHandler.CsClient, tagHandler.Region, resType, resIID)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfo, err
		}

		cblogger.Debug("aliCsTag ", response)

		// TODO: parse a single item
		resTagResources := AliTagResourcesResponse{}

		cblogger.Debug("resTagResources ", resTagResources)

		for _, aliTagResource := range response.TagResource {
			cblogger.Debug("aliTagResource ", aliTagResource)

			tagInfo = irs.KeyValue{Key: *aliTagResource.TagKey, Value: *aliTagResource.TagValue}
			cblogger.Debug("tagInfo ", tagInfo)

		}
	case "nas":
		if tagHandler.NasClient == nil {
			cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
			return tagInfo, errors.New("NAS client is not initialized - programming error")
		}
		response, err := aliNasListTag(tagHandler.NasClient, tagHandler.Region, resType, resIID)
		if err != nil {
			// NAS tag API not supported: only warn and return an empty result
			if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
				cblogger.Warnf("NAS tag API not supported in this region: %v", err)
				return tagInfo, nil
			}
			cblogger.Error(err.Error())
			return tagInfo, err
		}
		cblogger.Debug("aliNasTag ", response)

		// find the tag for the given key
		for _, nasTag := range response.TagResources.TagResource {
			if nasTag.TagKey == key {
				tagInfo = irs.KeyValue{Key: nasTag.TagKey, Value: nasTag.TagValue}
				cblogger.Debug("tagInfo ", tagInfo)
				break
			}
		}
	case "rds":
		if tagHandler.RDSClient == nil {
			return tagInfo, errors.New("RDS client is not initialized")
		}
		rdsTags, err := aliRDSListTag(tagHandler.RDSClient, tagHandler.Region, resIID)
		if err != nil {
			cblogger.Error(err.Error())
			return tagInfo, err
		}
		for _, t := range rdsTags {
			if t.Key == key {
				tagInfo = t
				break
			}
		}
	}

	return tagInfo, nil
}

// RemoveTag removes the tag of the resource. The request is asynchronous, so it waits until the tag is gone, then returns true.
func (tagHandler *AlibabaTagHandler) RemoveTag(resType irs.RSType, resIID irs.IID, key string) (bool, error) {
	hiscallInfo := GetCallLogScheme(tagHandler.Region, call.TAG, resIID.NameId, "RemoveTag()")
	regionID := tagHandler.Region.Region

	alibabaResourceType, err := GetAlibabaResourceType(resType)
	if err != nil {
		return false, err
	}

	alibabaApiType, err := GetAliTargetApi(resType)
	if err != nil {
		return false, err
	}

	switch alibabaApiType {
	case "ecs":
		queryParams := map[string]string{}
		queryParams["RegionId"] = regionID
		queryParams["ResourceType"] = alibabaResourceType
		queryParams["ResourceId"] = resIID.SystemId
		queryParams["Tag.1.Key"] = key

		start := call.Start()
		response, err := CallEcsRequest(resType, tagHandler.Client, tagHandler.Region, "RemoveTags", queryParams)
		LoggingInfo(hiscallInfo, start)

		if err != nil {
			cblogger.Error(err.Error())
			LoggingError(hiscallInfo, err)
		}
		cblogger.Debug(response.GetHttpContentString())

		cblogger.Infof("Successfully deleted %q Task\n", resIID.SystemId)

		expectStatus := false // expected: the tag must be gone, so false
		result, err := WaitForEcsTagExist(tagHandler.Client, tagHandler.Region, resType, resIID, key, expectStatus)
		if err != nil {
			return false, err
		}
		cblogger.Debug("Expect Status ", expectStatus, ", result Status ", result)
		if !result {
			return false, errors.New("waitForTagExist Error ")
		}
	case "cs": // cs : container service

		response, err := aliRemoveCsTag(tagHandler.CsClient, tagHandler.Region, resType, resIID, key)
		if err != nil {
			return false, err
		}
		cblogger.Debug("AddCsTags response", response)

	case "slb":

		// The deletable tag format is
		//[{"TagKey":"Key1","TagValue":"Value1"},{"TagKey":"Key2","TagValue":"Value2"}]
		// so look up the nlb tags and delete them in that format
		tagListResponse, err := DescribeDescribeNlbTags(tagHandler.SlbClient, tagHandler.Region, resType, resIID, key)
		if err != nil {
			// handle a DescribeTags API failure
			cblogger.Error("Error in DescribeDescribeNlbTags:", err)
			return false, err
		}
		cblogger.Debug("tagListResponse", tagListResponse)

		// var tagResponse DescribeTagsResponse
		var tagResponse slb.DescribeTagsResponse
		err = json.Unmarshal([]byte(tagListResponse.GetHttpContentString()), &tagResponse)
		if err != nil {
			cblogger.Error("Failed to parse DescribeTags response:", err)
			return false, err
		}

		var targetTagValue string
		for _, tag := range tagResponse.TagSets.TagSet {
			if tag.TagKey == key {
				targetTagValue = tag.TagValue
				break
			}
		}

		// if no TagValue was found for the TagKey
		if targetTagValue == "" {
			cblogger.Error("TagKey not found in DescribeTags response")
			return false, fmt.Errorf("TagKey %s not found", key)
		}

		queryParams := map[string]string{}
		queryParams["RegionId"] = regionID
		queryParams["ResourceType"] = alibabaResourceType
		queryParams["LoadBalancerId"] = resIID.SystemId
		queryParams["Tags"] = fmt.Sprintf(`[{"TagKey":"%s","TagValue":"%s"}]`, key, targetTagValue)

		start := call.Start()
		response, err := CallNlbRequest(resType, tagHandler.SlbClient, tagHandler.Region, "RemoveTags", queryParams)
		LoggingInfo(hiscallInfo, start)

		if err != nil {
			cblogger.Error(err.Error())
			LoggingError(hiscallInfo, err)
		}
		cblogger.Debug(response.GetHttpContentString())

		cblogger.Infof("Successfully deleted %q Task\n", resIID.SystemId)

		expectStatus := false // expected: the tag must be gone, so false
		result, err := WaitForNlbTagExist(tagHandler.SlbClient, tagHandler.Region, resType, resIID, key, expectStatus)
		if err != nil {
			return false, err
		}
		cblogger.Debug("Expect Status ", expectStatus, ", result Status ", result)
		if !result {
			return false, errors.New("waitForTagExist Error ")
		}
	case "nas":
		if tagHandler.NasClient == nil {
			cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
			return false, errors.New("NAS client is not initialized - programming error")
		}
		response, err := aliRemoveNasTag(tagHandler.NasClient, tagHandler.Region, resType, resIID, key)
		if err != nil {
			// NAS tag API not supported: only warn and treat as success
			if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
				cblogger.Warnf("NAS tag API not supported in this region: %v", err)
				return true, nil
			}
			return false, err
		}
		cblogger.Debug("RemoveNasTags response", response)
	case "rds":
		if tagHandler.RDSClient == nil {
			return false, errors.New("RDS client is not initialized")
		}
		if err := aliRDSRemoveTag(tagHandler.RDSClient, tagHandler.Region, resIID, key); err != nil {
			cblogger.Error(err.Error())
			return false, err
		}
	}
	return true, nil
}

// Find tags by tag key or value
// resType: ALL | VPC, SUBNET, etc.,.  for ecs: Ddh, Disk, Eni, Image, Instance, KeyPair, LaunchTemplate, ReservedInstance, Securitygroup, Snapshot, SnapshotPolicy, Volume,
// keyword: The keyword to search for in the tag key or value.
// if you want to find all tags, set keyword to "" or "*".
// Resources of the given type that have tags. Unlike ListTag, which needs a resourceId, this covers a wider range.
func (tagHandler *AlibabaTagHandler) FindTag(resType irs.RSType, keyword string) ([]*irs.TagInfo, error) {

	var tagInfoList []*irs.TagInfo

	regionInfo := tagHandler.Region
	regionID := tagHandler.Region.Region

	alibabaResourceType, err := GetAlibabaResourceType(resType)

	if err != nil {
		return tagInfoList, err
	}

	cblogger.Debug("resType : ", resType)
	switch resType {

	case "VM", irs.VM:
		responseTagList, err := aliEcsTagList(tagHandler.Client, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "KEY", irs.KEY:
		responseTagList, err := aliEcsTagList(tagHandler.Client, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "SG", irs.SG:
		responseTagList, err := aliEcsTagList(tagHandler.Client, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "DISK", irs.DISK:
		responseTagList, err := aliEcsTagList(tagHandler.Client, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "MYIMAGE", irs.MYIMAGE:
		responseTagList, err := aliMyImageTagList(tagHandler.Client, regionInfo, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "VPC", irs.VPC:
		responseTagList, err := aliVpcTagList(tagHandler.VpcClient, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "SUBNET", irs.SUBNET:
		responseTagList, err := aliSubnetTagList(tagHandler.VpcClient, regionInfo, alibabaResourceType, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "CLUSTER", irs.CLUSTER: // cs : container service
		responseTagList, err := aliClusterTagList(tagHandler.CsClient, regionInfo, resType, keyword)
		if err != nil {
			cblogger.Error(err)
		}
		cblogger.Debug("aliEcsTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "FILESYSTEM", irs.FILESYSTEM:
		if tagHandler.NasClient == nil {
			cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
			return tagInfoList, errors.New("NAS client is not initialized - programming error")
		}
		responseTagList, err := aliNasTagList(tagHandler.NasClient, tagHandler.Region, resType, keyword)
		if err != nil {
			// NAS tag API not supported: only warn and return an empty result
			if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
				cblogger.Warnf("NAS tag API not supported in this region: %v", err)
			} else {
				cblogger.Error(err)
			}
		}
		cblogger.Debug("aliNasTag response : ", responseTagList)

		tagInfoList = append(tagInfoList, responseTagList...)

	case "ALL", irs.ALL:
		// declare a slice of all resource types
		allResourceTypes := []irs.RSType{irs.VM, irs.KEY, irs.SG, irs.DISK, irs.MYIMAGE, irs.VPC, irs.SUBNET, irs.CLUSTER, irs.FILESYSTEM}

		// query tags per resource type
		for _, resourceType := range allResourceTypes {
			switch resourceType {
			case irs.VM, irs.KEY, irs.SG, irs.DISK:
				responseTagList, err := aliEcsTagList(tagHandler.Client, regionInfo, alibabaResourceType, resourceType, keyword)
				if err != nil {
					cblogger.Errorf("Error retrieving tags for %s: %v", resourceType, err)
				} else {
					tagInfoList = append(tagInfoList, responseTagList...)
				}

			case irs.MYIMAGE:
				responseTagList, err := aliMyImageTagList(tagHandler.Client, regionInfo, keyword)
				if err != nil {
					cblogger.Errorf("Error retrieving tags for MYIMAGE: %v", err)
				} else {
					tagInfoList = append(tagInfoList, responseTagList...)
				}

			case irs.VPC:
				responseTagList, err := aliVpcTagList(tagHandler.VpcClient, regionInfo, alibabaResourceType, resourceType, keyword)
				if err != nil {
					cblogger.Errorf("Error retrieving tags for VPC: %v", err)
				} else {
					tagInfoList = append(tagInfoList, responseTagList...)
				}

			case irs.SUBNET:
				responseTagList, err := aliSubnetTagList(tagHandler.VpcClient, regionInfo, alibabaResourceType, resourceType, keyword)
				if err != nil {
					cblogger.Errorf("Error retrieving tags for SUBNET: %v", err)
				} else {
					tagInfoList = append(tagInfoList, responseTagList...)
				}

			case irs.CLUSTER:
				// CLUSTER tag lookup
				clusters, err := aliDescribeClustersV1(tagHandler.CsClient, regionID)
				if err != nil {
					cblogger.Errorf("Error retrieving clusters: %v", err)
				} else {
					for _, cluster := range clusters {
						for _, aliTag := range cluster.Tags {
							if *(aliTag.Key) == keyword {
								aTagInfo := irs.TagInfo{
									ResIId:  irs.IID{SystemId: *cluster.ClusterId},
									ResType: resourceType,
									TagList: []irs.KeyValue{
										{Key: "TagKey", Value: *aliTag.Key},
										{Key: "TagValue", Value: *aliTag.Value},
									},
								}
								tagInfoList = append(tagInfoList, &aTagInfo)
							}
						}
					}
				}

			case irs.FILESYSTEM:
				if tagHandler.NasClient == nil {
					cblogger.Error("NAS client is nil - this should not happen. Check TagHandler initialization.")
					break
				}
				responseTagList, err := aliNasTagList(tagHandler.NasClient, regionInfo, resourceType, keyword)
				if err != nil {
					// NAS tag API not supported: only warn and continue
					if strings.Contains(err.Error(), "InvalidAction.NotFound") || strings.Contains(err.Error(), "not found") {
						cblogger.Warnf("NAS tag API not supported in this region: %v", err)
					} else {
						cblogger.Errorf("Error retrieving tags for FILESYSTEM: %v", err)
					}
				} else {
					tagInfoList = append(tagInfoList, responseTagList...)
				}
			}
		}
	}
	return tagInfoList, nil
}

/*
*
 */
func validateCreateTag(client *ecs.Client, regionInfo idrv.RegionInfo, resType irs.RSType, resIID irs.IID, tag irs.KeyValue) error {
	hiscallInfo := GetCallLogScheme(regionInfo, call.TAG, resIID.NameId, "GetTag()")

	regionID := regionInfo.Region

	// Check Tag Exists
	queryParams := map[string]string{}
	queryParams["RegionId"] = regionID
	queryParams["ResourceType"] = string(resType)
	queryParams["ResourceId"] = resIID.SystemId
	queryParams["Tag.1.Key"] = tag.Key

	start := call.Start()
	response, err := CallEcsRequest(resType, client, regionInfo, "DescribeTags", queryParams)
	LoggingInfo(hiscallInfo, start)

	if err != nil {
		cblogger.Error(err.Error())
		LoggingError(hiscallInfo, err)
	}
	cblogger.Debug(response.GetHttpContentString())

	return nil
}

// ExtractTagsDescribeInfo converts an ECS tag into TagInfo
func ExtractTagsDescribeInfo(aliTag *ecs.Tag) (irs.TagInfo, error) {
	var tagInfo irs.TagInfo

	tagList := []irs.KeyValue{}
	tagList = append(tagList, irs.KeyValue{Key: "TagKey", Value: aliTag.TagKey})
	tagList = append(tagList, irs.KeyValue{Key: "TagValue", Value: aliTag.TagValue})
	tagInfo.TagList = tagList

	// add KeyValueList
	keyValueList, errKeyValue := ConvertKeyValueList(aliTag)
	if errKeyValue != nil {
		cblogger.Error(errKeyValue)
	} else {
		tagInfo.KeyValueList = keyValueList
	}

	cblogger.Debug("tagInfo ", tagInfo)

	return tagInfo, nil
}

// FindTag needs the TagResource, not the Tag
func ExtractTagResourceInfo(tagResource *AliTagResource) (irs.TagInfo, error) {

	var tagInfo irs.TagInfo
	tagInfo.ResType = irs.RSType(tagResource.ResourceType)
	tagInfo.ResIId = irs.IID{SystemId: tagResource.ResourceId}

	tagList := []irs.KeyValue{}
	tagList = append(tagList, irs.KeyValue{Key: "TagKey", Value: tagResource.TagKey})
	tagList = append(tagList, irs.KeyValue{Key: "TagValue", Value: tagResource.TagValue})
	tagInfo.TagList = tagList

	return tagInfo, nil
}

// NAS tag helpers

// aliAddNasTag adds a tag to NAS file system using TagResources API
func aliAddNasTag(client *nas.Client, regionInfo idrv.RegionInfo, resType irs.RSType, resIID irs.IID, tag irs.KeyValue) (*nas.TagResourcesResponse, error) {
	request := nas.CreateTagResourcesRequest()
	request.Scheme = "https"
	request.ResourceType = "filesystem"
	request.ResourceId = &[]string{resIID.SystemId}
	request.Tag = &[]nas.TagResourcesTag{
		{
			Key:   tag.Key,
			Value: tag.Value,
		},
	}

	response, err := client.TagResources(request)
	if err != nil {
		return nil, fmt.Errorf("failed to add tag to NAS file system: %w", err)
	}

	return response, nil
}

// aliNasListTag lists tags for NAS file system using ListTagResources API
func aliNasListTag(client *nas.Client, regionInfo idrv.RegionInfo, resType irs.RSType, resIID irs.IID) (*nas.ListTagResourcesResponse, error) {
	request := nas.CreateListTagResourcesRequest()
	request.Scheme = "https"
	request.ResourceType = "filesystem"
	request.ResourceId = &[]string{resIID.SystemId}

	response, err := client.ListTagResources(request)
	if err != nil {
		return nil, fmt.Errorf("failed to list tags for NAS file system: %w", err)
	}

	return response, nil
}

// aliNasTagList lists all NAS file systems and their tags that match the keyword
func aliNasTagList(client *nas.Client, regionInfo idrv.RegionInfo, resType irs.RSType, keyword string) ([]*irs.TagInfo, error) {
	var tagInfoList []*irs.TagInfo

	// first list all file systems
	request := nas.CreateDescribeFileSystemsRequest()
	request.Scheme = "https"

	response, err := client.DescribeFileSystems(request)
	if err != nil {
		return nil, fmt.Errorf("failed to describe file systems: %w", err)
	}

	// then list the tags of each file system
	for _, fs := range response.FileSystems.FileSystem {
		// tags of the file system
		tagRequest := nas.CreateListTagResourcesRequest()
		tagRequest.Scheme = "https"
		tagRequest.ResourceType = "filesystem"
		tagRequest.ResourceId = &[]string{fs.FileSystemId}

		tagResponse, err := client.ListTagResources(tagRequest)
		if err != nil {
			cblogger.Warnf("Failed to get tags for file system %s: %v", fs.FileSystemId, err)
			continue
		}

		// find tags matching the keyword
		for _, tag := range tagResponse.TagResources.TagResource {
			if keyword == "" || keyword == "*" || tag.TagKey == keyword || tag.TagValue == keyword {
				aTagInfo := irs.TagInfo{
					ResIId:  irs.IID{SystemId: fs.FileSystemId},
					ResType: resType,
					TagList: []irs.KeyValue{
						{Key: "TagKey", Value: tag.TagKey},
						{Key: "TagValue", Value: tag.TagValue},
					},
				}
				tagInfoList = append(tagInfoList, &aTagInfo)
			}
		}
	}

	return tagInfoList, nil
}

// aliRemoveNasTag removes a tag from NAS file system using UntagResources API
func aliRemoveNasTag(client *nas.Client, regionInfo idrv.RegionInfo, resType irs.RSType, resIID irs.IID, key string) (*nas.UntagResourcesResponse, error) {
	request := nas.CreateUntagResourcesRequest()
	request.Scheme = "https"
	request.ResourceType = "filesystem"
	request.ResourceId = &[]string{resIID.SystemId}
	request.TagKey = &[]string{key}

	response, err := client.UntagResources(request)
	if err != nil {
		return nil, fmt.Errorf("failed to remove tag from NAS file system: %w", err)
	}

	return response, nil
}

func aliRDSAddTag(rdsClient *rds.Client, region idrv.RegionInfo, resIID irs.IID, tag irs.KeyValue) error {
	request := rds.CreateTagResourcesRequest()
	request.RegionId = region.Region
	request.ResourceType = "INSTANCE"
	request.ResourceId = &[]string{resIID.SystemId}
	request.Tag = &[]rds.TagResourcesTag{
		{Key: tag.Key, Value: tag.Value},
	}
	_, err := rdsClient.TagResources(request)
	return err
}

func aliRDSListTag(rdsClient *rds.Client, region idrv.RegionInfo, resIID irs.IID) ([]irs.KeyValue, error) {
	request := rds.CreateListTagResourcesRequest()
	request.RegionId = region.Region
	request.ResourceType = "INSTANCE"
	request.ResourceId = &[]string{resIID.SystemId}
	response, err := rdsClient.ListTagResources(request)
	if err != nil {
		return nil, err
	}
	var tags []irs.KeyValue
	for _, item := range response.TagResources.TagResource {
		tags = append(tags, irs.KeyValue{Key: item.TagKey, Value: item.TagValue})
	}
	return tags, nil
}

func aliRDSRemoveTag(rdsClient *rds.Client, region idrv.RegionInfo, resIID irs.IID, key string) error {
	request := rds.CreateUntagResourcesRequest()
	request.RegionId = region.Region
	request.ResourceType = "INSTANCE"
	request.ResourceId = &[]string{resIID.SystemId}
	request.TagKey = &[]string{key}
	_, err := rdsClient.UntagResources(request)
	return err
}
