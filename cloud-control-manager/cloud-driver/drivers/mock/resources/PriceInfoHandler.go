// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Mock Driver.
//
// by CB-Spider Team, 2023.12.

package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	cblog "github.com/cloud-barista/cb-log"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

type MockPriceInfoHandler struct {
	Region   idrv.RegionInfo
	MockName string
}

const (
	COMPUTE_INSTANCE      = "Compute Instance"
	STORAGE               = "Storage"
	NETWORK_LOAD_BALANCER = "Network Load Balancer"
)

// productFamilies is the order ListProductFamily reports families in.
var productFamilies = []string{COMPUTE_INSTANCE, STORAGE, NETWORK_LOAD_BALANCER}

// onDemandPolicy is the only pricing policy the Spider price view returns.
const onDemandPolicy = "OnDemand"

// mockPriceInfoDir holds one JSON file per product; its "category" field names the product family.
const mockPriceInfoDir = "cloud-control-manager/cloud-driver/drivers/mock/resources/price-info/mock-price-info"

// ====================================================
// Mock price info file formats

// InstanceData is a Compute Instance product.
type InstanceData struct {
	Category     string       `json:"category"`
	InstanceName string       `json:"instanceName"`
	InstanceInfo InstanceInfo `json:"instanceInfo"`
	PricingList  PricingList  `json:"pricingList"`
}

// InstanceInfo is the CSP product info of a Compute Instance. Memory is in MiB and Storage in GB.
type InstanceInfo struct {
	RegionName            string `json:"regionName"`
	InstanceType          string `json:"instanceType"`
	Vcpu                  string `json:"vcpu"`
	Clock                 string `json:"clock"`
	Memory                string `json:"memory"`
	Storage               string `json:"storage"`
	ProcessorArchitecture string `json:"processorArchitecture"`
	Os                    string `json:"os"`
	ProcessorFeatures     string `json:"processorFeatures"`
}

// StorageData is a Storage product.
type StorageData struct {
	Category    string      `json:"category"`
	StorageName string      `json:"storageName"`
	StorageInfo StorageInfo `json:"storageInfo"`
	PricingList PricingList `json:"pricingList"`
}

type StorageInfo struct {
	RegionName  string `json:"regionName"`
	StorageType string `json:"storageType"`
	MaxVolume   string `json:"maxVolume"`
	MaxIOPS     string `json:"maxIOPS"`
}

// NLBData is a Network Load Balancer product.
type NLBData struct {
	Category    string      `json:"category"`
	NLBName     string      `json:"nlbName"`
	NLBInfo     NLBInfo     `json:"nlbInfo"`
	PricingList PricingList `json:"pricingList"`
}

type NLBInfo struct {
	RegionName string `json:"regionName"`
}

// PricingList is the CSP price info of a product, common to all families.
type PricingList struct {
	PayAsYouGo PayAsYouGo   `json:"payAsYouGo"`
	SavingPlan []SavingPlan `json:"savingPlan"`
}

type PayAsYouGo struct {
	PricingId string `json:"priceId"`
	Unit      string `json:"unit"`
	Currency  string `json:"currency"`
	Price     string `json:"price"`
}

type SavingPlan struct {
	PricingId string `json:"priceId"`
	Term      string `json:"term"`
	Unit      string `json:"unit"`
	Currency  string `json:"currency"`
	Price     string `json:"price"`
}

// ====================================================

// mockPriceItem is one product of a region in the Spider price view.
type mockPriceItem struct {
	family string
	price  irs.Price
	// attrs holds the values a filter can match, keyed by lower-case filter key.
	attrs map[string]string
}

// ListProductFamily returns the product families that have price info in regionName.
func (handler *MockPriceInfoHandler) ListProductFamily(regionName string) ([]string, error) {
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called ListProductFamily()!")

	items, err := loadMockPriceItems(regionName, false)
	if err != nil {
		cblogger.Error(err)
		return nil, err
	}

	found := map[string]bool{}
	for _, item := range items {
		found[item.family] = true
	}
	familyList := []string{}
	for _, family := range productFamilies {
		if found[family] {
			familyList = append(familyList, family)
		}
	}
	return familyList, nil
}

// GetPriceInfo returns the OnDemand prices of productFamily in regionName as Spider price JSON.
//
// Filters are ANDed, and keys and values are compared case-insensitively:
//   - product: ProductId, SpecName (VMSpecName), VCpu.Count, VCpu.ClockGHz, MemSizeMiB, DiskSizeGB,
//     and any field of the product's CSPProductInfo by its JSON name (e.g. instanceType, os, storageType)
//   - price: PricingPolicy (always OnDemand), PricingId, Unit, Currency, Price
//
// A key that no product has, including reserved-term keys such as LeaseContractLength, matches nothing.
func (handler *MockPriceInfoHandler) GetPriceInfo(productFamily string, regionName string, filterList []irs.KeyValue, simpleVMSpecInfo bool) (string, error) {
	cblogger := cblog.GetLogger("CB-SPIDER")
	cblogger.Info("Mock Driver: called GetPriceInfo()!")

	if !isMockProductFamily(productFamily) {
		err := fmt.Errorf("%s is not a supported product family", productFamily)
		cblogger.Error(err)
		return "", err
	}

	items, err := loadMockPriceItems(regionName, simpleVMSpecInfo)
	if err != nil {
		cblogger.Error(err)
		return "", err
	}

	cloudPrice := irs.CloudPrice{
		Meta:       irs.Meta{Version: "0.5", Description: "Multi-Cloud Price Info"},
		CloudName:  "MOCK",
		RegionName: regionName,
		PriceList:  []irs.Price{},
	}
	for _, item := range items {
		if item.family == productFamily && matchFilters(item.attrs, filterList) {
			cloudPrice.PriceList = append(cloudPrice.PriceList, item.price)
		}
	}

	resultJson, err := json.MarshalIndent(cloudPrice, "", "    ")
	if err != nil {
		cblogger.Error(err)
		return "", err
	}
	return string(resultJson), nil
}

func isMockProductFamily(productFamily string) bool {
	for _, family := range productFamilies {
		if family == productFamily {
			return true
		}
	}
	return false
}

// matchFilters reports whether attrs has every filter key with an equal value.
func matchFilters(attrs map[string]string, filterList []irs.KeyValue) bool {
	for _, filter := range filterList {
		value, ok := attrs[strings.ToLower(strings.TrimSpace(filter.Key))]
		if !ok || !strings.EqualFold(value, strings.TrimSpace(filter.Value)) {
			return false
		}
	}
	return true
}

// loadMockPriceItems reads the products of regionName from the mock price info files.
func loadMockPriceItems(regionName string, simpleVMSpecInfo bool) ([]mockPriceItem, error) {
	if strings.TrimSpace(regionName) == "" {
		return nil, errors.New("regionName is empty")
	}

	cbspiderRoot := os.Getenv("CBSPIDER_ROOT")
	if cbspiderRoot == "" {
		return nil, errors.New("$CBSPIDER_ROOT is not set")
	}
	priceInfoDir := filepath.Join(cbspiderRoot, mockPriceInfoDir)

	files, err := os.ReadDir(priceInfoDir)
	if err != nil {
		return nil, err
	}

	items := []mockPriceItem{}
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(priceInfoDir, file.Name()))
		if err != nil {
			return nil, err
		}
		item, itemRegion, err := toMockPriceItem(data, simpleVMSpecInfo)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file.Name(), err)
		}
		if itemRegion == regionName {
			items = append(items, item)
		}
	}
	return items, nil
}

// toMockPriceItem converts one mock price info file into the Spider price view and returns its region.
func toMockPriceItem(data []byte, simpleVMSpecInfo bool) (mockPriceItem, string, error) {
	var header struct {
		Category string `json:"category"`
	}
	if err := json.Unmarshal(data, &header); err != nil {
		return mockPriceItem{}, "", err
	}

	var (
		productInfo irs.ProductInfo
		pricingList PricingList
		regionName  string
	)
	attrs := map[string]string{}

	switch header.Category {
	case COMPUTE_INSTANCE:
		var d InstanceData
		if err := json.Unmarshal(data, &d); err != nil {
			return mockPriceItem{}, "", err
		}
		info := d.InstanceInfo
		productInfo.ProductId = d.InstanceName
		if simpleVMSpecInfo {
			productInfo.VMSpecName = info.InstanceType
		} else {
			productInfo.VMSpecInfo = &irs.VMSpecInfo{
				Region:      info.RegionName,
				Name:        info.InstanceType,
				VCpu:        irs.VCpuInfo{Count: info.Vcpu, ClockGHz: info.Clock},
				MemSizeMiB:  info.Memory,
				DiskSizeGB:  info.Storage,
				DiskSizeGiB: mockStorageSizeGiB(info.Storage),
			}
		}
		productInfo.CSPProductInfo = info
		addJSONAttrs(attrs, info)
		attrs["specname"] = info.InstanceType
		attrs["vmspecname"] = info.InstanceType
		attrs["vcpu.count"] = info.Vcpu
		attrs["vcpu.clockghz"] = info.Clock
		attrs["memsizemib"] = info.Memory
		attrs["disksizegb"] = info.Storage
		pricingList, regionName = d.PricingList, info.RegionName

	case STORAGE:
		var d StorageData
		if err := json.Unmarshal(data, &d); err != nil {
			return mockPriceItem{}, "", err
		}
		productInfo.ProductId = d.StorageName
		productInfo.Description = d.StorageInfo.StorageType
		productInfo.CSPProductInfo = d.StorageInfo
		addJSONAttrs(attrs, d.StorageInfo)
		pricingList, regionName = d.PricingList, d.StorageInfo.RegionName

	case NETWORK_LOAD_BALANCER:
		var d NLBData
		if err := json.Unmarshal(data, &d); err != nil {
			return mockPriceItem{}, "", err
		}
		productInfo.ProductId = d.NLBName
		productInfo.Description = NETWORK_LOAD_BALANCER
		productInfo.CSPProductInfo = d.NLBInfo
		addJSONAttrs(attrs, d.NLBInfo)
		pricingList, regionName = d.PricingList, d.NLBInfo.RegionName

	default:
		return mockPriceItem{}, "", fmt.Errorf("unknown category %q", header.Category)
	}

	payg := pricingList.PayAsYouGo
	onDemand := irs.OnDemand{
		PricingId:   payg.PricingId,
		Unit:        payg.Unit,
		Currency:    payg.Currency,
		Price:       payg.Price,
		Description: "Pay-as-you-go pricing policy",
	}

	attrs["productid"] = productInfo.ProductId
	attrs["pricingpolicy"] = onDemandPolicy
	attrs["pricingid"] = onDemand.PricingId
	attrs["unit"] = onDemand.Unit
	attrs["currency"] = onDemand.Currency
	attrs["price"] = onDemand.Price

	return mockPriceItem{
		family: header.Category,
		price: irs.Price{
			ZoneName:    "NA",
			ProductInfo: productInfo,
			PriceInfo:   irs.PriceInfo{OnDemand: onDemand, CSPPriceInfo: pricingList},
		},
		attrs: attrs,
	}, regionName, nil
}

// addJSONAttrs adds the string fields of v to attrs, keyed by their lower-case JSON names.
func addJSONAttrs(attrs map[string]string, v interface{}) {
	data, err := json.Marshal(v)
	if err != nil {
		return
	}
	var fields map[string]interface{}
	if err := json.Unmarshal(data, &fields); err != nil {
		return
	}
	for key, value := range fields {
		if s, ok := value.(string); ok {
			attrs[strings.ToLower(key)] = s
		}
	}
}

// mockStorageSizeGiB converts the mock Storage (decimal GB) to GiB; "-1", "0" and invalid values are kept as "-1"/"0".
func mockStorageSizeGiB(storageGB string) string {
	gb, err := strconv.ParseInt(storageGB, 10, 64)
	if err != nil || gb < 0 {
		return "-1"
	}
	return irs.ConvertDecimalGBToGiBInt64(gb)
}
