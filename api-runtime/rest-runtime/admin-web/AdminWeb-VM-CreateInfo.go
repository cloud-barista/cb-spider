// Proxy for AdminWeb(Multi-Connection VM) of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista

package adminweb

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	cres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/labstack/echo/v4"
)

//====================================== Multi-Connection VM: data for the Add VM dialog
//
// The Add VM dialog needs, for every connection, its VPC/Subnets, SecurityGroups, KeyPairs and the
// recently created Image/Spec of its CSP region: 4 requests per connection from the browser before.
// They are fetched on the server side and streamed per connection (see streamPerConnection).
// Every list is optional, as before: a list that cannot be fetched is sent empty.

// vmCreateInfoSubnet is the part of a subnet the dialog uses (same field names as cres.SubnetInfo).
type vmCreateInfoSubnet struct {
	IId  cres.IID `json:"IId"`
	Zone string   `json:"Zone"`
}

// vmCreateInfoVPC is the part of a VPC the dialog uses (same field names as cres.VPCInfo).
type vmCreateInfoVPC struct {
	IId            cres.IID             `json:"IId"`
	SubnetInfoList []vmCreateInfoSubnet `json:"SubnetInfoList"`
}

// vmCreateInfoSG is the part of a SecurityGroup the dialog uses (same field names as cres.SecurityInfo).
type vmCreateInfoSG struct {
	IId    cres.IID `json:"IId"`
	VpcIID cres.IID `json:"VpcIID"`
}

// vmCreateInfoKeyPair is the part of a KeyPair the dialog uses (same field names as cres.KeyPairInfo).
type vmCreateInfoKeyPair struct {
	IId cres.IID `json:"IId"`
}

// vmCreateInfo is one streamed line: the Add VM dialog data of one connection.
type vmCreateInfo struct {
	Connection     string                `json:"connection"`
	VPCs           []vmCreateInfoVPC     `json:"vpcs"`
	SecurityGroups []vmCreateInfoSG      `json:"securitygroups"`
	KeyPairs       []vmCreateInfoKeyPair `json:"keypairs"`
	Recents        json.RawMessage       `json:"recents"` // recent Image/Spec list, as returned by /spider/vm/imagespecrecent
}

// fetchRecentImageSpecs returns the 10 Image/Spec combinations most recently used to create VMs in the
// CSP region of the connection (same query as the dialog sent before), or an empty JSON list.
// Without a provider or region the list would mix other regions, so it is left empty then.
func fetchRecentImageSpecs(connName string) json.RawMessage {
	empty := json.RawMessage("[]")
	provider, _ := getProviderName(connName)
	regionName, err := getRegionName(connName)
	if provider == "" || err != nil {
		return empty
	}
	region, _, _ := getRegionZone(regionName)
	if region == "" {
		return empty
	}

	params := url.Values{}
	params.Set("CSP", provider)
	params.Set("Region", region)
	params.Set("Limit", "10")
	params.Set("SortBy", "last_created_at")
	params.Set("SortOrder", "desc")
	resp, err := httpGetWithAuth(spiderBaseURL() + "/spider/vm/imagespecrecent?" + params.Encode())
	if err != nil {
		return empty
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK || !json.Valid(body) || string(body) == "null" {
		return empty
	}
	return json.RawMessage(body)
}

// CSPs whose public image names end with a release date that the CSP rotates: an old image is
// removed when a new one is published (ex: Alibaba ubuntu_24_04_x64_20G_alibase_20261016.vhd →
// ..._alibase_20261123.vhd), so a recently used image name can be gone already.
var datedImageProviders = map[string]bool{"ALIBABA": true}

// datedImageName matches an image name ending with a date (8 digits) and an optional extension;
// group 1 is the prefix before the date, group 2 the extension.
// e.g. "ubuntu_24_04_x64_20G_alibase_20261016.vhd" → "ubuntu_24_04_x64_20G_alibase_", ".vhd"
var datedImageName = regexp.MustCompile(`^(.+_)\d{8}(\.[A-Za-z0-9]+)?$`)

// latestDatedImage returns the latest image of the same prefix as imageName (the same way as
// SpiderWatch's "__prefix:" image names): the lexicographically last name in imageNames that starts
// with the prefix, since the date makes the latest name the last one. The candidate must also have the
// same extension and length, so only the date differs (not "..._alibase_gpu_20261123.vhd"). It returns imageName unchanged
// if the name has no date or no image of the prefix is listed.
func latestDatedImage(imageName string, imageNames []string) string {
	m := datedImageName.FindStringSubmatch(imageName)
	if m == nil {
		return imageName
	}
	prefix, ext := m[1], m[2]
	latest := ""
	for _, name := range imageNames {
		if strings.HasPrefix(name, prefix) && strings.HasSuffix(name, ext) &&
			datedImageName.MatchString(name) && len(name) == len(imageName) && name > latest {
			latest = name
		}
	}
	if latest == "" {
		return imageName
	}
	return latest
}

// replaceDatedRecentImages sets each recent's ImageName to the latest image of its prefix, and drops a
// recent that then repeats an earlier Image/Spec pair (the list is sorted by the latest use first).
func replaceDatedRecentImages(recents json.RawMessage, imageNames []string) json.RawMessage {
	var list []map[string]any
	if err := json.Unmarshal(recents, &list); err != nil || len(list) == 0 {
		return recents
	}
	seen := map[string]bool{}
	result := make([]map[string]any, 0, len(list))
	for _, recent := range list {
		if image, ok := recent["ImageName"].(string); ok {
			recent["ImageName"] = latestDatedImage(image, imageNames)
		}
		key := fmt.Sprintf("%v\x00%v", recent["ImageName"], recent["SpecName"])
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, recent)
	}
	body, err := json.Marshal(result)
	if err != nil {
		return recents
	}
	return body
}

// refreshDatedRecentImages replaces the dated image names of the recent Image/Spec list with the latest
// public image of the same prefix, for the CSPs that rotate their dated images (datedImageProviders).
// Other CSPs, or a failure to list the images, keep the list as it is.
func refreshDatedRecentImages(connName string, recents json.RawMessage) json.RawMessage {
	if string(recents) == "[]" {
		return recents
	}
	if provider, _ := getProviderName(connName); !datedImageProviders[strings.ToUpper(provider)] {
		return recents
	}
	resBody, err := getResourceList_with_Connection_JsonByte(connName, "vmimage")
	if err != nil {
		cblog.Info("VM create info: images of " + connName + " are not listed: " + err.Error())
		return recents
	}
	var images struct {
		ImageList []*cres.ImageInfo `json:"image"`
	}
	if err := json.Unmarshal(resBody, &images); err != nil || len(images.ImageList) == 0 {
		return recents
	}
	names := make([]string, 0, len(images.ImageList))
	for _, image := range images.ImageList {
		if image == nil {
			continue
		}
		name := image.Name
		if name == "" {
			name = image.IId.NameId
		}
		names = append(names, name)
	}
	return replaceDatedRecentImages(recents, names)
}

// fetchVMCreateInfo gets the Add VM dialog data of one connection; the 4 lists are fetched at the same time.
func fetchVMCreateInfo(connName string) vmCreateInfo {
	info := vmCreateInfo{
		Connection:     connName,
		VPCs:           []vmCreateInfoVPC{},
		SecurityGroups: []vmCreateInfoSG{},
		KeyPairs:       []vmCreateInfoKeyPair{},
		Recents:        json.RawMessage("[]"),
	}

	var wg sync.WaitGroup
	wg.Add(4)
	go func() {
		defer wg.Done()
		vpcs, err := fetchVPCs(connName)
		if err != nil {
			cblog.Info("VM create info: VPCs of " + connName + " are not listed: " + err.Error())
			return
		}
		for _, vpc := range vpcs {
			if vpc == nil {
				continue
			}
			item := vmCreateInfoVPC{IId: vpc.IId, SubnetInfoList: []vmCreateInfoSubnet{}}
			for _, subnet := range vpc.SubnetInfoList {
				item.SubnetInfoList = append(item.SubnetInfoList, vmCreateInfoSubnet{IId: subnet.IId, Zone: subnet.Zone})
			}
			info.VPCs = append(info.VPCs, item)
		}
	}()
	go func() {
		defer wg.Done()
		sgs, err := fetchSecurityGroups(connName)
		if err != nil {
			cblog.Info("VM create info: SecurityGroups of " + connName + " are not listed: " + err.Error())
			return
		}
		for _, sg := range sgs {
			if sg != nil {
				info.SecurityGroups = append(info.SecurityGroups, vmCreateInfoSG{IId: sg.IId, VpcIID: sg.VpcIID})
			}
		}
	}()
	go func() {
		defer wg.Done()
		keyPairs, err := fetchKeyPairs(connName)
		if err != nil {
			cblog.Info("VM create info: KeyPairs of " + connName + " are not listed: " + err.Error())
			return
		}
		for _, keyPair := range keyPairs {
			if keyPair != nil {
				info.KeyPairs = append(info.KeyPairs, vmCreateInfoKeyPair{IId: keyPair.IId})
			}
		}
	}()
	go func() {
		defer wg.Done()
		info.Recents = refreshDatedRecentImages(connName, fetchRecentImageSpecs(connName))
	}()
	wg.Wait()
	return info
}

// VMCreateInfo streams the Add VM dialog data of the given connections, one JSON line each,
// in the order the connections finish.
// GET /spider/adminweb/vm-createinfo?ids=conn1,conn2
func VMCreateInfo(c echo.Context) error {
	return streamPerConnection(c, connectionIDs(c), func(connName string) any { return fetchVMCreateInfo(connName) })
}
