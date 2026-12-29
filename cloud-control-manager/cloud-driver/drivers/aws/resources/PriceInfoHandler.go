package resources

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/aws/awserr"

	"github.com/aws/aws-sdk-go/service/pricing"
)

type AwsPriceInfoHandler struct {
	Region         idrv.RegionInfo
	Client         *pricing.Pricing
	CredentialInfo idrv.CredentialInfo // for the EC2 DescribeInstanceTypes call of the VMSpecInfo
}

func (priceInfoHandler *AwsPriceInfoHandler) ListProductFamily(regionName string) ([]string, error) {
	var result []string
	input := &pricing.GetAttributeValuesInput{
		AttributeName: aws.String("productfamily"),
		MaxResults:    aws.Int64(32),
		ServiceCode:   aws.String("AmazonEC2"),
	}
	for {
		attributeValues, err := priceInfoHandler.Client.GetAttributeValues(input)
		if err != nil {
			if aerr, ok := err.(awserr.Error); ok {
				switch aerr.Code() {
				case pricing.ErrCodeInternalErrorException:
					cblogger.Error(pricing.ErrCodeInternalErrorException, aerr.Error())
				case pricing.ErrCodeInvalidParameterException:
					cblogger.Error(pricing.ErrCodeInvalidParameterException, aerr.Error())
				case pricing.ErrCodeNotFoundException:
					cblogger.Error(pricing.ErrCodeNotFoundException, aerr.Error())
				case pricing.ErrCodeInvalidNextTokenException:
					cblogger.Error(pricing.ErrCodeInvalidNextTokenException, aerr.Error())
				case pricing.ErrCodeExpiredNextTokenException:
					cblogger.Error(pricing.ErrCodeExpiredNextTokenException, aerr.Error())
				default:
					cblogger.Error(aerr.Error())
				}
			} else {
				cblogger.Error(err.Error())
			}
		}
		for _, attributeValue := range attributeValues.AttributeValues {
			result = append(result, *attributeValue.Value)
		}
		if attributeValues.NextToken != nil {
			input = &pricing.GetAttributeValuesInput{
				NextToken: attributeValues.NextToken,
			}
		} else {
			break
		}
	}

	return result, nil
}

func (priceInfoHandler *AwsPriceInfoHandler) GetPriceInfo(productFamily string, regionName string, filterList []irs.KeyValue, simpleVMSpecInfo bool) (string, error) {
	currentRegion := regionName
	if currentRegion == "" {
		currentRegion = priceInfoHandler.Region.Region
	}

	result := &irs.CloudPrice{
		Meta:       irs.Meta{Version: "0.5", Description: "Multi-Cloud Price Info"},
		CloudName:  "AWS",
		RegionName: currentRegion,
		PriceList:  []irs.Price{},
	}

	priceMap := make(map[string]irs.Price)

	cblogger.Info("productFamily : ", productFamily)
	cblogger.Info("filter value : ", filterList)

	svc := priceInfoHandler.Client

	filters := []*pricing.Filter{}

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("marketoption"),
		Value: aws.String("OnDemand"),
	})

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("operatingSystem"),
		Value: aws.String("Linux"),
	})

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("tenancy"),
		Value: aws.String("Shared"),
	})

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("preInstalledSw"),
		Value: aws.String("NA"),
	})

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("capacitystatus"),
		Value: aws.String("Used"),
	})

	filters = append(filters, &pricing.Filter{
		Type:  aws.String("TERM_MATCH"),
		Field: aws.String("currentGeneration"),
		Value: aws.String("Yes"),
	})

	if regionName != "" {
		filters = append(filters, &pricing.Filter{
			Type:  aws.String("EQUALS"),
			Field: aws.String("regionCode"),
			Value: aws.String(regionName),
		})
	} else {
		filters = append(filters, &pricing.Filter{
			Type:  aws.String("EQUALS"),
			Field: aws.String("regionCode"),
			Value: aws.String(priceInfoHandler.Region.Region),
		})
	}

	userFilters, err := setProductsInputRequestFilter(filterList)
	if err != nil {
		cblogger.Error(err)
		return "", err
	}
	filters = append(filters, userFilters...)

	cblogger.Info("filters", filters)

	// The size filters (DiskSizeGB, Gpu.MemSizeGB) are applied to the result VMSpecInfo,
	// so the VMSpecInfo is built for them even in the simple mode.
	sizeFilter := newAwsPriceSizeFilter(filterList)
	buildVMSpecInfo := !simpleVMSpecInfo || sizeFilter.isSet()

	input := &pricing.GetProductsInput{
		ServiceCode: aws.String("AmazonEC2"),
		Filters:     filters,
		MaxResults:  aws.Int64(100),
	}

	err = svc.GetProductsPages(input,
		func(page *pricing.GetProductsOutput, lastPage bool) bool {
			for _, awsPrice := range page.PriceList {
				productInfoMap := awsPrice["product"].(map[string]interface{})
				productFamilyVal, ok := productInfoMap["productFamily"].(string)
				if !ok {
					continue
				}

				if productFamilyVal != "Compute Instance" && productFamilyVal != "Compute Instance (bare metal)" {
					continue
				}
				productInfo, err := ExtractProductInfo(awsPrice, productFamilyVal, !buildVMSpecInfo)
				if err != nil {
					cblogger.Error(err)
					continue
				}

				for termsKey, termsValue := range awsPrice["terms"].(map[string]interface{}) {
					if termsKey != "OnDemand" {
						continue
					}

					for _, policyValue := range termsValue.(map[string]interface{}) {
						priceDimensions := make(map[string]interface{})
						termAttributes := make(map[string]interface{})
						sku := ""

						if priceDimensionsVal, ok := policyValue.(map[string]interface{})["priceDimensions"]; ok {
							priceDimensions = priceDimensionsVal.(map[string]interface{})
						}
						if termAttributesVal, ok := policyValue.(map[string]interface{})["termAttributes"]; ok {
							termAttributes = termAttributesVal.(map[string]interface{})
						}
						if skuVal, ok := policyValue.(map[string]interface{})["sku"]; ok {
							skuValString, ok := skuVal.(string)
							if ok {
								sku = skuValString
							}
						}

						for priceDimensionsKey, priceDimensionsValue := range priceDimensions {
							isFiltered := OnDemandPolicyFilter(priceDimensionsKey, priceDimensionsValue.(map[string]interface{}), termAttributes, sku, filterList)
							if isFiltered {
								continue
							}

							var onDemand irs.OnDemand
							onDemand.PricingId = priceDimensionsKey
							onDemand.Description = fmt.Sprintf("%s", priceDimensionsValue.(map[string]interface{})["description"])
							for key, val := range priceDimensionsValue.(map[string]interface{})["pricePerUnit"].(map[string]interface{}) {
								onDemand.Currency = key

								priceStr := fmt.Sprintf("%s", val)
								priceFloat, err := strconv.ParseFloat(priceStr, 64)
								if err == nil {
									parts := strings.Split(priceStr, ".")
									decimalDigits := 0
									if len(parts) > 1 {
										decimalDigits = len(strings.TrimRight(parts[1], "0"))
									}

									if decimalDigits < 2 {
										onDemand.Price = fmt.Sprintf("%.2f", priceFloat)
									} else {
										trimmedPrice := strings.TrimRight(fmt.Sprintf("%f", priceFloat), "0")
										if trimmedPrice[len(trimmedPrice)-1] == '.' {
											trimmedPrice = trimmedPrice[:len(trimmedPrice)-1]
										}
										onDemand.Price = trimmedPrice
									}
								} else {
									onDemand.Price = priceStr
								}

								if key == "USD" {
									break
								}
							}

							unitStr := fmt.Sprintf("%s", priceDimensionsValue.(map[string]interface{})["unit"])
							if unitStr == "Hrs" {
								onDemand.Unit = "Hour"
							} else {
								onDemand.Unit = unitStr
							}

							aPrice, ok := AppendOnDemandToPrice(priceMap, productInfo, onDemand, awsPrice)
							if !ok {
								priceMap[productInfo.ProductId] = aPrice
							}
						}
					}
				}
			}
			return true
		})

	if err != nil {
		cblogger.Error(err)
		return "", err
	}

	// Use the same VM spec values as the VMSpec API (EC2 DescribeInstanceTypes) where possible.
	var ec2Specs map[string]irs.VMSpecInfo
	if buildVMSpecInfo && len(priceMap) > 0 {
		ec2Specs = priceInfoHandler.getEC2VMSpecMap(currentRegion)
	}

	priceList := []irs.Price{}
	for _, value := range priceMap {
		info := value.ProductInfo.VMSpecInfo
		if info != nil {
			if spec, ok := ec2Specs[info.Name]; ok {
				applyEC2VMSpec(info, spec)
			}
		}
		if !sizeFilter.matched(info) {
			continue
		}
		if simpleVMSpecInfo && info != nil {
			value.ProductInfo.VMSpecName = info.Name
			value.ProductInfo.VMSpecInfo = nil
		}
		priceList = append(priceList, value)
	}

	result.PriceList = priceList
	resultString, err := json.Marshal(result)
	if err != nil {
		cblogger.Error(err)
		return "", err
	}

	return string(resultString), nil
}

func setProductsInputRequestFilter(filterList []irs.KeyValue) ([]*pricing.Filter, error) {
	requestFilters := []*pricing.Filter{}

	if filterList != nil {
		for _, filter := range filterList {
			if filter.Key == "ProductId" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("sku"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "SpecName" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("instanceType"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "VCpu.Count" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("vcpu"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "MemSizeMiB" {
				filterValue := convertMiBtoGiBStringWithUnitForFilter(filter.Value)
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("memory"),
					Value: aws.String(filterValue),
				})
			}
			if filter.Key == "Gpu.Count" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("gpu"),
					Value: aws.String(filter.Value),
				})
			}
			// Numeric DiskSizeGB and Gpu.MemSizeGB values are applied to the result VMSpecInfo (see awsPriceSizeFilter).
			// A non-numeric DiskSizeGB value is a Pricing "storage" text (ex: "900 GB NVMe SSD"), as before.
			if filter.Key == "DiskSizeGB" && !isNumericFilterValue(filter.Value) {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("storage"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "OSDistribution" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("operatingSystem"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "preInstalledSw" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("preInstalledSw"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "PricingId" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("rateCode"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "PricingPolicy" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("terms"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "Unit" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("unit"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "Currency" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("pricePerUnit"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "Price" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("USD"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "LeaseContractLength" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("LeaseContractLength"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "OfferingClass" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("OfferingClass"),
					Value: aws.String(filter.Value),
				})
			}
			if filter.Key == "PurchaseOption" {
				requestFilters = append(requestFilters, &pricing.Filter{
					Type:  aws.String("TERM_MATCH"),
					Field: aws.String("PurchaseOption"),
					Value: aws.String(filter.Value),
				})
			}
		}
	}
	return requestFilters, nil
}

func ExtractProductInfo(jsonValue aws.JSONValue, productFamily string, simpleVMSpecInfo bool) (irs.ProductInfo, error) {
	var productInfo irs.ProductInfo

	jsonString, err := json.MarshalIndent(jsonValue["product"].(map[string]interface{})["attributes"], "", "    ")
	if err != nil {
		cblogger.Error(err)
		return productInfo, err
	}
	switch productFamily {
	case "Compute Instance", "Compute Instance (bare metal)":
		err := setVMspecInfo(&productInfo, string(jsonString), simpleVMSpecInfo)
		if err != nil {
			return productInfo, err
		}
	case "Storage":
		ReplaceEmptyWithNAforStorage(&productInfo)
	case "Load Balancer-Network":
		ReplaceEmptyWithNAforLoadBalancerNetwork(&productInfo)
	default:
		ReplaceEmptyWithNA(&productInfo)
	}

	err = json.Unmarshal(jsonString, &productInfo)
	if err != nil {
		cblogger.Error(err)
		return productInfo, err
	}

	productId := fmt.Sprintf("%s", jsonValue["product"].(map[string]interface{})["sku"])
	productInfo.ProductId = productId
	productInfo.Description = fmt.Sprintf("productFamily= %s, version= %s", jsonValue["product"].(map[string]interface{})["productFamily"], jsonValue["version"])
	productInfo.CSPProductInfo = jsonValue["product"]

	return productInfo, nil
}

func setVMspecInfo(productInfo *resources.ProductInfo, jsonValueString string, simpleVMSpecInfo bool) error {
	var jsonData map[string]string
	if err := json.Unmarshal([]byte(jsonValueString), &jsonData); err != nil {
		return fmt.Errorf("failed to parse JSON: %w", err)
	}

	instanceType := jsonData["instanceType"]
	if instanceType == "" {
		return errors.New("missing required field: instanceType")
	}

	if simpleVMSpecInfo {
		productInfo.VMSpecName = instanceType
		return nil
	}

	vcpu := jsonData["vcpu"]
	if vcpu == "" {
		return errors.New("missing required field: vcpu")
	}

	regionCode := jsonData["regionCode"]
	if regionCode == "" {
		return errors.New("missing required field: regionCode")
	}

	var gpuInfo []irs.GpuInfo
	if gpuCount, ok := jsonData["gpu"]; ok && gpuCount != "0" {
		gpu, err := awsPriceGpuInfo(gpuCount, jsonData["gpuMemory"])
		if err != nil {
			return err
		}
		gpuInfo = []irs.GpuInfo{gpu}
	}

	productInfo.VMSpecInfo = &irs.VMSpecInfo{
		Region:      regionCode,
		Name:        instanceType,
		VCpu:        irs.VCpuInfo{Count: vcpu, ClockGHz: "-1"},
		MemSizeMiB:  awsPriceMemSizeMiB(jsonData["memory"]),
		DiskSizeGiB: awsPriceStorageSizeGiB(jsonData["storage"]),
		Gpu:         gpuInfo,
	}
	irs.FillVMSpecSizeGB(productInfo.VMSpecInfo)

	return nil
}

// awsPriceMemSizeMiB converts the Pricing "memory" attribute (ex: "0.5 GiB", "2048.0 GiB") to MiB, "-1" if not a number.
func awsPriceMemSizeMiB(memory string) string {
	gib := extractNumericValue(memory)
	if gib < 0 {
		return "-1"
	}
	return strconv.FormatInt(int64(math.Round(gib*1024)), 10)
}

// awsPriceGpuInfo returns the GPU info from the Pricing "gpu" and "gpuMemory" attributes.
// "gpu" is the GPU count, fractional for a partial GPU (ex: "0.125").
// "gpuMemory" is the total GPU memory of the instance (ex: p4d.24xlarge "320 GB HBM2" = 8 x A100 40GB),
// in vendor sizes, which are GiB (A100 40GB = 40 GiB).
func awsPriceGpuInfo(gpuCount string, gpuMemory string) (irs.GpuInfo, error) {
	count, err := strconv.ParseFloat(gpuCount, 64)
	if err != nil {
		return irs.GpuInfo{}, fmt.Errorf("failed to parse gpu: %w", err)
	}
	gpuInfo := irs.GpuInfo{
		Count:           gpuCount,
		Mfr:             "NA",
		Model:           "NA",
		MemSizeGiB:      "-1",
		TotalMemSizeGiB: "-1",
	}
	if total := extractNumericValue(gpuMemory); total >= 0 {
		gpuInfo.TotalMemSizeGiB = strconv.FormatInt(int64(math.Round(total)), 10)
		if count > 0 {
			gpuInfo.MemSizeGiB = strconv.FormatInt(int64(math.Round(total/count)), 10)
		}
	}
	return gpuInfo, nil
}

// awsPriceStorageRegex matches the Pricing "storage" attribute: "[<count> x ]<size>[ GB|TB] ...".
var awsPriceStorageRegex = regexp.MustCompile(`^(?:(\d+)\s*x\s*)?(\d+(?:\.\d+)?)\s*(GB|TB)?\b`)

// awsPriceStorageSizeGiB converts the Pricing "storage" attribute, the instance store volumes in decimal GB,
// to the total size in GiB, as the VMSpec does with InstanceStorageInfo.TotalSizeInGB.
// ex) "EBS only" => "0", "125 GB NVMe SSD" => "116", "8 x 940 NVMe SSD" => "7001", unknown => "-1"
func awsPriceStorageSizeGiB(storage string) string {
	storage = strings.TrimSpace(storage)
	if storage == "" {
		return "-1"
	}
	if strings.HasPrefix(strings.ToLower(storage), "ebs only") {
		return "0"
	}
	m := awsPriceStorageRegex.FindStringSubmatch(storage)
	if m == nil {
		return "-1"
	}
	count := 1.0
	if m[1] != "" {
		count, _ = strconv.ParseFloat(m[1], 64)
	}
	size, _ := strconv.ParseFloat(m[2], 64)
	if m[3] == "TB" {
		size *= 1000
	}
	return irs.ConvertDecimalGBToGiBInt64(int64(math.Round(count * size)))
}

// awsPriceSizeFilter holds the filters on VM spec sizes that are applied to the result VMSpecInfo,
// not sent to the Pricing API: the Pricing attributes have other units and formats
// ("gpuMemory" is the total GPU memory of the instance in vendor sizes, "storage" is a text such as "900 GB NVMe SSD"),
// while the filters use the values of the response, which are the same as the VMSpec API.
type awsPriceSizeFilter struct {
	diskSizeGB   *float64 // DiskSizeGB: local disk size in decimal GB ("0" for EBS only)
	gpuMemSizeGB *float64 // Gpu.MemSizeGB: memory size of one GPU in decimal GB
}

// newAwsPriceSizeFilter returns the size filters of the filter list.
// A non-numeric DiskSizeGB value is sent to the Pricing API as a "storage" filter instead,
// and a non-numeric Gpu.MemSizeGB value is ignored.
func newAwsPriceSizeFilter(filterList []irs.KeyValue) awsPriceSizeFilter {
	var sizeFilter awsPriceSizeFilter
	for _, filter := range filterList {
		var target **float64
		switch filter.Key {
		case "DiskSizeGB":
			target = &sizeFilter.diskSizeGB
		case "Gpu.MemSizeGB":
			target = &sizeFilter.gpuMemSizeGB
		default:
			continue
		}
		value, err := strconv.ParseFloat(strings.TrimSpace(filter.Value), 64)
		if err != nil {
			if filter.Key == "Gpu.MemSizeGB" {
				cblogger.Warnf("Ignoring the Gpu.MemSizeGB filter with a non-numeric value: %q", filter.Value)
			}
			continue
		}
		*target = &value
	}
	return sizeFilter
}

func (sizeFilter awsPriceSizeFilter) isSet() bool {
	return sizeFilter.diskSizeGB != nil || sizeFilter.gpuMemSizeGB != nil
}

// matched reports whether the VMSpecInfo passes all size filters.
func (sizeFilter awsPriceSizeFilter) matched(info *irs.VMSpecInfo) bool {
	if !sizeFilter.isSet() {
		return true
	}
	if info == nil {
		return false
	}
	if sizeFilter.diskSizeGB != nil && !awsPriceSizeEqual(info.DiskSizeGB, *sizeFilter.diskSizeGB) {
		return false
	}
	if sizeFilter.gpuMemSizeGB != nil {
		found := false
		for _, gpu := range info.Gpu {
			if awsPriceSizeEqual(gpu.MemSizeGB, *sizeFilter.gpuMemSizeGB) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func isNumericFilterValue(value string) bool {
	_, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	return err == nil
}

// awsPriceSizeEqual reports whether a size value of the VMSpecInfo equals the filter value.
// "-1" (not provided) never matches.
func awsPriceSizeEqual(size string, filterValue float64) bool {
	value, err := strconv.ParseFloat(size, 64)
	return err == nil && value >= 0 && value == filterValue
}

// getEC2VMSpecMap returns the VMSpecInfo of every instance type of the region by instance type name,
// built from EC2 DescribeInstanceTypes in the same way as the VMSpec API.
// On an error it returns nil, and the values from the Pricing attributes are kept.
func (priceInfoHandler *AwsPriceInfoHandler) getEC2VMSpecMap(region string) map[string]irs.VMSpecInfo {
	vmSpecHandler := AwsVmSpecHandler{Region: idrv.RegionInfo{Region: region}, CredentialInfo: priceInfoHandler.CredentialInfo}
	instanceTypes, err := vmSpecHandler.describeInstanceTypes(nil)
	if err != nil {
		cblogger.Warnf("Failed to get the instance types of %s from EC2, the VM spec values of the Pricing attributes are used: %v", region, err)
		return nil
	}
	specs := make(map[string]irs.VMSpecInfo, len(instanceTypes))
	for _, instanceType := range instanceTypes {
		specs[string(instanceType.InstanceType)] = ExtractVMSpecInfo(region, instanceType)
	}
	return specs
}

// applyEC2VMSpec sets the vCPU, memory, local disk and GPU values of a PriceInfo VMSpecInfo
// from the VMSpecInfo of EC2 DescribeInstanceTypes, so that they are the same as the VMSpec API.
// The Gpu list of the Pricing attributes is kept when EC2 reports no GPU, such as AWS AI chips
// (Trainium/Inferentia), which the VMSpec API reports only in Accelerator.
func applyEC2VMSpec(info *irs.VMSpecInfo, spec irs.VMSpecInfo) {
	if info == nil {
		return
	}
	info.VCpu = spec.VCpu
	info.MemSizeMiB = spec.MemSizeMiB
	info.DiskSizeGiB = spec.DiskSizeGiB
	if len(spec.Gpu) > 0 {
		info.Gpu = append([]irs.GpuInfo(nil), spec.Gpu...)
	}
	irs.FillVMSpecSizeGB(info)
}

func extractNumericValue(input string) float64 {
	fields := strings.Fields(input)
	if len(fields) == 0 {
		return -1
	}
	value, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return -1
	}
	return value
}

func AppendOnDemandToPrice(priceMap map[string]irs.Price, productInfo irs.ProductInfo, onDemand irs.OnDemand, jsonValue aws.JSONValue) (irs.Price, bool) {
	productId := productInfo.ProductId
	aPrice, ok := priceMap[productId]

	if ok {
		cblogger.Info("product exist ", productId)
		aPrice.PriceInfo.OnDemand = onDemand
		priceMap[productId] = aPrice
		return aPrice, true
	} else {
		cblogger.Info("product not exist ", productId)

		newPriceInfo := irs.PriceInfo{}
		newPriceInfo.OnDemand = onDemand
		newPriceInfo.CSPPriceInfo = jsonValue

		newPrice := irs.Price{}
		newPrice.ZoneName = "NA"
		newPrice.PriceInfo = newPriceInfo
		newPrice.ProductInfo = productInfo

		priceMap[productId] = newPrice

		return newPrice, true
	}
}

func convertMiBtoGiBStringWithUnitForFilter(mibStr string) string {
	mibVal, err := strconv.ParseFloat(mibStr, 64)
	if err != nil {
		return mibStr
	}

	gibVal := mibVal / 1024
	if gibVal == float64(int64(gibVal)) {
		return fmt.Sprintf("%d GiB", int64(gibVal))
	}

	return fmt.Sprintf("%.1f GiB", gibVal)
}

func OnDemandPolicyFilter(priceDimensionsKey string, priceDimensions map[string]interface{}, termAttributes map[string]interface{}, sku string, filterList []irs.KeyValue) bool {
	isFiltered := false

	hasPricingPolicy := false
	pricingPolicyVal := ""

	hasPriceDimension := false
	priceDemensionVal := ""

	hasUnit := false
	unitVal := ""

	hasLeaseContractLength := false
	hasOfferingClass := false
	hasPurchaseOption := false

	if filterList != nil {

		for _, filter := range filterList {
			if filter.Key == "pricingPolicy" {
				hasPricingPolicy = true
				pricingPolicyVal = filter.Value
				continue
			}

			if filter.Key == "pricingId" {
				hasPriceDimension = true
				priceDemensionVal = filter.Value
				continue
			}
			if filter.Key == "unit" {
				hasUnit = true
				unitVal = filter.Value
				continue
			}
			if filter.Key == "leaseContractLength" {
				hasLeaseContractLength = true
				break
			}
			if filter.Key == "offeringClass" {
				hasOfferingClass = true
				break
			}
			if filter.Key == "purchaseOption" {
				hasPurchaseOption = true
				break
			}
		}
	}

	if hasLeaseContractLength || hasOfferingClass || hasPurchaseOption {
		cblogger.Info("filtered by reserved options ", hasLeaseContractLength, hasOfferingClass, hasPurchaseOption)
		return true
	}

	if hasPricingPolicy {
		if pricingPolicyVal != "OnDemand" {
			cblogger.Info("filtered by pricingPolicy ", pricingPolicyVal, priceDimensions["pricingPolicy"])
			return true
		}
	}
	if hasUnit {
		for key, val := range priceDimensions["pricePerUnit"].(map[string]interface{}) {
			if key == "USD" {
				if unitVal != val {
					cblogger.Info("filtered by price per unit ", unitVal, priceDimensions["pricePerUnit"])
					return true
				}
				break
			}
		}
	}

	if hasPriceDimension {
		if priceDemensionVal != priceDimensionsKey {
			cblogger.Info("filtered by priceDimension ", priceDemensionVal, priceDimensionsKey)
			return true
		}
	}
	return isFiltered
}
