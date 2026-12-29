package mocktest

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	cblog "github.com/cloud-barista/cb-log"
	mockres "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/mock/resources"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

var logLevel = flag.String("logLevel", "error", "Set the log level to 'info' or 'error'")
var logInitOnce = false

func initLog() {
	if !logInitOnce {
		flag.Parse()
		cblog.GetLogger("CB-SPIDER")
		cblog.SetLevel(*logLevel)
		logInitOnce = true
	}
}

// setSpiderRoot points CBSPIDER_ROOT at this repository when it is not set,
// so the mock price info files can be found.
func setSpiderRoot(t *testing.T) {
	t.Helper()
	if os.Getenv("CBSPIDER_ROOT") != "" {
		return
	}
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("CBSPIDER_ROOT", root)
}

func newHandler(t *testing.T) *mockres.MockPriceInfoHandler {
	t.Helper()
	initLog()
	setSpiderRoot(t)
	return &mockres.MockPriceInfoHandler{}
}

func TestListProductFamily(t *testing.T) {
	handler := newHandler(t)

	testCases := []struct {
		regionName string
		expected   []string
	}{
		{"mercury", []string{mockres.COMPUTE_INSTANCE, mockres.STORAGE, mockres.NETWORK_LOAD_BALANCER}},
		{"venus", []string{mockres.COMPUTE_INSTANCE}},
		{"pluto", []string{}},
	}

	for _, tc := range testCases {
		results, err := handler.ListProductFamily(tc.regionName)
		if err != nil {
			t.Fatalf("ListProductFamily(%q) returned an error: %v", tc.regionName, err)
		}
		if !reflect.DeepEqual(results, tc.expected) {
			t.Errorf("ListProductFamily(%q) = %v, expected %v", tc.regionName, results, tc.expected)
		}
	}

	if _, err := handler.ListProductFamily(""); err == nil {
		t.Error("ListProductFamily with an empty region returned no error")
	}
}

type priceTestCase struct {
	name       string
	filterList []irs.KeyValue
	expected   []string // expected ProductIds
}

func kv(pairs ...string) []irs.KeyValue {
	list := []irs.KeyValue{}
	for i := 0; i+1 < len(pairs); i += 2 {
		list = append(list, irs.KeyValue{Key: pairs[i], Value: pairs[i+1]})
	}
	return list
}

func runPriceTestCases(t *testing.T, productFamily string, testCases []priceTestCase) {
	handler := newHandler(t)

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			cloudPrice := getPriceInfo(t, handler, productFamily, "mercury", tc.filterList, false)
			ids := productIds(cloudPrice)
			expected := append([]string{}, tc.expected...)
			sort.Strings(expected)
			if !reflect.DeepEqual(ids, expected) {
				t.Errorf("filter %v returned %v, expected %v", tc.filterList, ids, expected)
			}
		})
	}
}

func TestGetComputeInstancePriceInfo(t *testing.T) {
	all := []string{"mock.enhnace1.mercury", "mock.standard1.mercury", "mock.standard2.mercury"}

	runPriceTestCases(t, mockres.COMPUTE_INSTANCE, []priceTestCase{
		{"nil filter", nil, all},
		{"empty filter", kv(), all},
		{"ProductId", kv("ProductId", "mock.enhnace1.mercury"), []string{"mock.enhnace1.mercury"}},
		{"case-insensitive key and value", kv("productid", "MOCK.ENHNACE1.MERCURY"), []string{"mock.enhnace1.mercury"}},
		{"unknown key", kv("noField", "mock.enhnace1.mercury"), nil},
		{"SpecName", kv("SpecName", "mock.standard1"), []string{"mock.standard1.mercury"}},
		{"VCpu.Count", kv("VCpu.Count", "8"), []string{"mock.enhnace1.mercury"}},
		{"MemSizeMiB", kv("MemSizeMiB", "32768"), []string{"mock.standard1.mercury"}},
		{"DiskSizeGB", kv("DiskSizeGB", "100"), []string{"mock.standard1.mercury", "mock.standard2.mercury"}},
		{"CSP field", kv("vcpu", "20"), []string{"mock.standard2.mercury"}},
		{"PricingPolicy OnDemand", kv("PricingPolicy", "OnDemand"), all},
		{"PricingPolicy Reserved", kv("PricingPolicy", "Reserved"), nil},
		{"Price", kv("Price", "0.3"), []string{"mock.standard1.mercury", "mock.standard2.mercury"}},
		{"product and price filters", kv("DiskSizeGB", "100", "Price", "0.3", "VCpu.Count", "2"), []string{"mock.standard1.mercury"}},
		{"product and price filters, no match", kv("ProductId", "mock.enhnace1.mercury", "Price", "0.3"), nil},
		{"reserved term key", kv("LeaseContractLength", "1 Year"), nil},
	})
}

func TestGetStoragePriceInfo(t *testing.T) {
	runPriceTestCases(t, mockres.STORAGE, []priceTestCase{
		{"nil filter", nil, []string{"mock.storage1.mercury"}},
		{"ProductId", kv("ProductId", "mock.storage1.mercury"), []string{"mock.storage1.mercury"}},
		{"unknown key", kv("noField", "mock.storage1.mercury"), nil},
		{"storageType", kv("storageType", "SSD"), []string{"mock.storage1.mercury"}},
		{"storageType, no match", kv("storageType", "HDD"), nil},
		{"Unit", kv("Unit", "GB-Mo"), []string{"mock.storage1.mercury"}},
		{"PricingPolicy", kv("PricingPolicy", "OnDemand"), []string{"mock.storage1.mercury"}},
		{"reserved term key", kv("LeaseContractLength", "1 Year"), nil},
	})
}

func TestGetNLBPriceInfo(t *testing.T) {
	runPriceTestCases(t, mockres.NETWORK_LOAD_BALANCER, []priceTestCase{
		{"nil filter", nil, []string{"mock.nlb.mercury"}},
		{"ProductId", kv("ProductId", "mock.nlb.mercury"), []string{"mock.nlb.mercury"}},
		{"unknown key", kv("noField", "mock.nlb.mercury"), nil},
		{"PricingPolicy", kv("PricingPolicy", "OnDemand"), []string{"mock.nlb.mercury"}},
		{"reserved term key", kv("LeaseContractLength", "1 Year"), nil},
	})
}

func TestGetPriceInfoResult(t *testing.T) {
	handler := newHandler(t)
	filter := kv("ProductId", "mock.enhnace1.mercury")

	// detailed mode: VMSpecInfo is set, MemSizeMiB is the file's MiB value as is
	cloudPrice := getPriceInfo(t, handler, mockres.COMPUTE_INSTANCE, "mercury", filter, false)
	if cloudPrice.Meta.Version != "0.5" || cloudPrice.CloudName != "MOCK" || cloudPrice.RegionName != "mercury" {
		t.Errorf("unexpected header: %+v %s %s", cloudPrice.Meta, cloudPrice.CloudName, cloudPrice.RegionName)
	}
	if len(cloudPrice.PriceList) != 1 {
		t.Fatalf("got %d products, expected 1", len(cloudPrice.PriceList))
	}
	price := cloudPrice.PriceList[0]
	spec := price.ProductInfo.VMSpecInfo
	if spec == nil {
		t.Fatal("VMSpecInfo is nil in detailed mode")
	}
	expectedSpec := irs.VMSpecInfo{Region: "mercury", Name: "mock.enhnace1", VCpu: irs.VCpuInfo{Count: "8", ClockGHz: "2.4"}, MemSizeMiB: "16384", DiskSizeGB: "40", DiskSizeGiB: "37"}
	if !reflect.DeepEqual(*spec, expectedSpec) {
		t.Errorf("VMSpecInfo = %+v, expected %+v", *spec, expectedSpec)
	}
	if price.ProductInfo.VMSpecName != "" {
		t.Errorf("VMSpecName = %q in detailed mode, expected empty", price.ProductInfo.VMSpecName)
	}
	expectedOnDemand := irs.OnDemand{PricingId: "mock.mercury.enhnace1.payg", Unit: "Hour", Currency: "USD", Price: "0.2", Description: "Pay-as-you-go pricing policy"}
	if price.PriceInfo.OnDemand != expectedOnDemand {
		t.Errorf("OnDemand = %+v, expected %+v", price.PriceInfo.OnDemand, expectedOnDemand)
	}
	if price.ProductInfo.CSPProductInfo == nil || price.PriceInfo.CSPPriceInfo == nil {
		t.Error("CSPProductInfo or CSPPriceInfo is empty")
	}

	// simple mode: only VMSpecName is set
	cloudPrice = getPriceInfo(t, handler, mockres.COMPUTE_INSTANCE, "mercury", filter, true)
	if len(cloudPrice.PriceList) != 1 {
		t.Fatalf("got %d products in simple mode, expected 1", len(cloudPrice.PriceList))
	}
	productInfo := cloudPrice.PriceList[0].ProductInfo
	if productInfo.VMSpecName != "mock.enhnace1" || productInfo.VMSpecInfo != nil {
		t.Errorf("simple mode: VMSpecName = %q, VMSpecInfo = %+v; expected mock.enhnace1 and nil", productInfo.VMSpecName, productInfo.VMSpecInfo)
	}

	// no product: PriceList is an empty list, not null
	jsonPriceInfo, err := handler.GetPriceInfo(mockres.COMPUTE_INSTANCE, "pluto", nil, false)
	if err != nil {
		t.Fatalf("GetPriceInfo for a region without products returned an error: %v", err)
	}
	var raw map[string]interface{}
	if err := json.Unmarshal([]byte(jsonPriceInfo), &raw); err != nil {
		t.Fatal(err)
	}
	if list, ok := raw["PriceList"].([]interface{}); !ok || len(list) != 0 {
		t.Errorf("PriceList = %v, expected []", raw["PriceList"])
	}
}

func TestGetPriceInfoErrors(t *testing.T) {
	handler := newHandler(t)

	if _, err := handler.GetPriceInfo("Unknown Family", "mercury", nil, false); err == nil {
		t.Error("GetPriceInfo with an unknown product family returned no error")
	}
	if _, err := handler.GetPriceInfo(mockres.COMPUTE_INSTANCE, "", nil, false); err == nil {
		t.Error("GetPriceInfo with an empty region returned no error")
	}

	t.Setenv("CBSPIDER_ROOT", "")
	if _, err := handler.GetPriceInfo(mockres.COMPUTE_INSTANCE, "mercury", nil, false); err == nil {
		t.Error("GetPriceInfo without CBSPIDER_ROOT returned no error")
	}
}

func getPriceInfo(t *testing.T, handler *mockres.MockPriceInfoHandler, productFamily, regionName string, filterList []irs.KeyValue, simple bool) irs.CloudPrice {
	t.Helper()
	jsonPriceInfo, err := handler.GetPriceInfo(productFamily, regionName, filterList, simple)
	if err != nil {
		t.Fatalf("GetPriceInfo returned an error: %v", err)
	}
	cblog.GetLogger("CB-SPIDER").Info(jsonPriceInfo)

	var cloudPrice irs.CloudPrice
	if err := json.Unmarshal([]byte(jsonPriceInfo), &cloudPrice); err != nil {
		t.Fatalf("Error unmarshaling JSON: %v", err)
	}
	return cloudPrice
}

func productIds(cloudPrice irs.CloudPrice) []string {
	ids := []string{}
	for _, price := range cloudPrice.PriceList {
		ids = append(ids, price.ProductInfo.ProductId)
	}
	sort.Strings(ids)
	return ids
}
