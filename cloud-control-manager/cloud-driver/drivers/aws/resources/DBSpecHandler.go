// Cloud Driver Interface of CB-Spider.
// The CB-Spider is a sub-Framework of the Cloud-Barista Multi-Cloud Project.
// The CB-Spider Mission is to connect all the clouds with a single interface.
//
//      * Cloud-Barista: https://github.com/cloud-barista
//
// This is Resouces interfaces of Cloud Driver.
//
// by CB-Spider Team, August 2026.

package resources

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go/aws"
	"github.com/aws/aws-sdk-go/service/ec2"
	"github.com/aws/aws-sdk-go/service/rds"
	call "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/call-log"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// awsInstanceClassDetail aggregates OrderableDBInstanceOption fields for one DBInstanceClass
// across all (EngineVersion, AZ, StorageType) combinations returned for the engine.
type awsInstanceClassDetail struct {
	minStorageGiB int64
	maxStorageGiB int64
}

// awsRDSClassToEC2Type converts an RDS instance class (e.g. "db.t3.medium") to the EC2
// instance type it is named after (e.g. "t3.medium"). RDS instance classes are documented
// by AWS to mirror EC2 instance types 1:1 in vCPU/Memory.
func awsRDSClassToEC2Type(dbInstanceClass string) string {
	return strings.TrimPrefix(dbInstanceClass, "db.")
}

const (
	// awsOrderableMaxRecords is the largest page size DescribeOrderableDBInstanceOptions accepts.
	awsOrderableMaxRecords = 1000
	// awsOrderableConcurrency bounds the per-engine-version calls running at the same time.
	awsOrderableConcurrency = 8
	// awsOrderableTimeout bounds one whole orderable-options lookup.
	awsOrderableTimeout = 120 * time.Second
)

// listAwsEngineVersions returns the engine versions DescribeDBEngineVersions reports for the engine.
func (handler *AwsRDBMSHandler) listAwsEngineVersions(ctx context.Context, awsEngineName string) ([]string, error) {
	var versions []string
	input := &rds.DescribeDBEngineVersionsInput{Engine: aws.String(awsEngineName)}
	err := handler.Client.DescribeDBEngineVersionsPagesWithContext(ctx, input, func(page *rds.DescribeDBEngineVersionsOutput, lastPage bool) bool {
		for _, v := range page.DBEngineVersions {
			if v.EngineVersion != nil && *v.EngineVersion != "" {
				versions = append(versions, *v.EngineVersion)
			}
		}
		return true
	})
	if err != nil {
		return nil, fmt.Errorf("DescribeDBEngineVersions failed for engine %s: %w", awsEngineName, err)
	}
	return versions, nil
}

// fetchAwsOrderableOptions returns all OrderableDBInstanceOptions of the engine, optionally for
// one DBInstanceClass. One engine-wide call pages through every (EngineVersion, AZ, StorageType)
// combination in sequence, which took over 200s for mariadb in us-east-2 (about 32,000 options)
// and exceeded the timeout. The lookup is therefore split by engine version, run in parallel
// with the largest page size, and the results are joined in engine version order.
func (handler *AwsRDBMSHandler) fetchAwsOrderableOptions(awsEngineName string, dbInstanceClass string) ([]*rds.OrderableDBInstanceOption, error) {
	ctx, cancel := context.WithTimeout(context.Background(), awsOrderableTimeout)
	defer cancel()

	versions, err := handler.listAwsEngineVersions(ctx, awsEngineName)
	if err != nil {
		return nil, err
	}
	if len(versions) == 0 {
		versions = []string{""} // no version list: query the whole engine at once
	}

	results := make([][]*rds.OrderableDBInstanceOption, len(versions))
	errs := make([]error, len(versions))
	sem := make(chan struct{}, awsOrderableConcurrency)
	var wg sync.WaitGroup
	for i, version := range versions {
		wg.Add(1)
		go func(i int, version string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			input := &rds.DescribeOrderableDBInstanceOptionsInput{
				Engine:     aws.String(awsEngineName),
				MaxRecords: aws.Int64(awsOrderableMaxRecords),
			}
			if version != "" {
				input.EngineVersion = aws.String(version)
			}
			if dbInstanceClass != "" {
				input.DBInstanceClass = aws.String(dbInstanceClass)
			}
			errs[i] = handler.Client.DescribeOrderableDBInstanceOptionsPagesWithContext(ctx, input, func(page *rds.DescribeOrderableDBInstanceOptionsOutput, lastPage bool) bool {
				results[i] = append(results[i], page.OrderableDBInstanceOptions...)
				return true
			})
			if errs[i] != nil {
				cancel() // stop the other calls; the lookup fails anyway
			}
		}(i, version)
	}
	wg.Wait()

	var options []*rds.OrderableDBInstanceOption
	for i, version := range versions {
		if errs[i] != nil {
			return nil, fmt.Errorf("DescribeOrderableDBInstanceOptions failed for engine %s version %s: %w", awsEngineName, version, errs[i])
		}
		options = append(options, results[i]...)
	}
	return options, nil
}

// fetchAwsInstanceClassDetails aggregates min/max storage (GiB, AWS's native unit) per
// DBInstanceClass over all OrderableDBInstanceOptions of the engine (all versions, since
// instance-class availability is queried here, not per-version meta capability).
func (handler *AwsRDBMSHandler) fetchAwsInstanceClassDetails(awsEngineName string) (map[string]*awsInstanceClassDetail, error) {
	options, err := handler.fetchAwsOrderableOptions(awsEngineName, "")
	if err != nil {
		return nil, err
	}

	details := map[string]*awsInstanceClassDetail{}
	for _, option := range options {
		if option.DBInstanceClass == nil || *option.DBInstanceClass == "" {
			continue
		}
		d, ok := details[*option.DBInstanceClass]
		if !ok {
			d = &awsInstanceClassDetail{}
			details[*option.DBInstanceClass] = d
		}
		if option.MinStorageSize != nil && *option.MinStorageSize > 0 && (d.minStorageGiB == 0 || *option.MinStorageSize < d.minStorageGiB) {
			d.minStorageGiB = *option.MinStorageSize
		}
		if option.MaxStorageSize != nil && *option.MaxStorageSize > d.maxStorageGiB {
			d.maxStorageGiB = *option.MaxStorageSize
		}
	}
	if len(details) == 0 {
		return nil, fmt.Errorf("DescribeOrderableDBInstanceOptions returned no instance classes for engine %s", awsEngineName)
	}
	return details, nil
}

// fetchAwsEC2InstanceTypeSpecs batch-queries EC2 DescribeInstanceTypes for the given EC2
// instance type names and returns vCPU/Memory per type. The names are passed as an
// "instance-type" filter, not as InstanceTypes: with InstanceTypes, EC2 fails the whole call
// when any name is unknown (e.g. RDS-only classes such as db.x2g.* have no EC2 type), which
// used to discard every result. With the filter, unknown names are just absent from the
// result and those classes alone fall back to VCpu/MemSizeMiB "-1".
func (handler *AwsRDBMSHandler) fetchAwsEC2InstanceTypeSpecs(ec2TypeNames []string) (map[string]*ec2.InstanceTypeInfo, error) {
	if handler.EC2Client == nil {
		return nil, fmt.Errorf("EC2 client is not available")
	}
	result := map[string]*ec2.InstanceTypeInfo{}
	const batchSize = 100
	for i := 0; i < len(ec2TypeNames); i += batchSize {
		end := i + batchSize
		if end > len(ec2TypeNames) {
			end = len(ec2TypeNames)
		}
		input := &ec2.DescribeInstanceTypesInput{
			Filters: []*ec2.Filter{{
				Name:   aws.String("instance-type"),
				Values: aws.StringSlice(ec2TypeNames[i:end]),
			}},
		}
		err := handler.EC2Client.DescribeInstanceTypesPages(input, func(page *ec2.DescribeInstanceTypesOutput, lastPage bool) bool {
			for _, info := range page.InstanceTypes {
				if info.InstanceType != nil {
					result[*info.InstanceType] = info
				}
			}
			return true
		})
		if err != nil {
			return nil, fmt.Errorf("EC2 DescribeInstanceTypes failed: %w", err)
		}
	}
	return result, nil
}

// buildAwsDBSpecInfo assembles a DBSpecInfo for one DBInstanceClass, using
// EC2 type specs when available (ec2Specs may be nil if the EC2 cross-query failed).
func (handler *AwsRDBMSHandler) buildAwsDBSpecInfo(cbEngine, className string, detail *awsInstanceClassDetail, ec2Specs map[string]*ec2.InstanceTypeInfo) *irs.DBSpecInfo {
	info := &irs.DBSpecInfo{
		Region:     handler.Region.Region,
		DBEngine:   cbEngine,
		Name:       className,
		VCpu:       irs.VCpuInfo{Count: "-1", ClockGHz: "-1"},
		MemSizeMiB: "-1",
	}
	if detail != nil {
		info.StorageSizeRangeGB = irs.StorageSizeRange{
			Min: irs.GiBToGB(detail.minStorageGiB),
			Max: irs.GiBToGB(detail.maxStorageGiB),
		}
	}

	ec2Type := awsRDSClassToEC2Type(className)
	if ec2Specs != nil {
		if spec, ok := ec2Specs[ec2Type]; ok && spec != nil {
			if spec.VCpuInfo != nil && spec.VCpuInfo.DefaultVCpus != nil {
				info.VCpu.Count = strconv.FormatInt(*spec.VCpuInfo.DefaultVCpus, 10)
			}
			if spec.ProcessorInfo != nil && spec.ProcessorInfo.SustainedClockSpeedInGhz != nil {
				info.VCpu.ClockGHz = strconv.FormatFloat(*spec.ProcessorInfo.SustainedClockSpeedInGhz, 'f', 1, 64)
			}
			if spec.MemoryInfo != nil && spec.MemoryInfo.SizeInMiB != nil {
				info.MemSizeMiB = strconv.FormatInt(*spec.MemoryInfo.SizeInMiB, 10)
			}
			info.KeyValueList = append(info.KeyValueList, irs.KeyValue{Key: "EC2InstanceType", Value: ec2Type})
			return info
		}
	}
	info.MarkStatic("VCpu.Count", fmt.Sprintf("EC2 DescribeInstanceTypes lookup for '%s' (derived from RDS class '%s') did not return a result; AWS RDS API itself does not expose vCPU.", ec2Type, className))
	info.MarkStatic("MemSizeMiB", fmt.Sprintf("EC2 DescribeInstanceTypes lookup for '%s' (derived from RDS class '%s') did not return a result; AWS RDS API itself does not expose Memory.", ec2Type, className))
	return info
}

func (handler *AwsRDBMSHandler) listDBSpecDetails(dbEngine string) (string, map[string]*awsInstanceClassDetail, map[string]*ec2.InstanceTypeInfo, error) {
	requestedEngine, err := irs.NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return "", nil, nil, err
	}
	allEngineNames := []awsRDBMSEngine{
		{"mysql", "mysql"},
		{"mariadb", "mariadb"},
		{"postgresql", "postgres"},
	}
	var awsEngineName string
	for _, eng := range allEngineNames {
		if eng.cbName == requestedEngine {
			awsEngineName = eng.awsName
			break
		}
	}
	if awsEngineName == "" {
		return "", nil, nil, fmt.Errorf("DBEngine '%s' is not supported by AWS RDS", requestedEngine)
	}

	details, err := handler.fetchAwsInstanceClassDetails(awsEngineName)
	if err != nil {
		return "", nil, nil, err
	}

	ec2TypeNames := make([]string, 0, len(details))
	for className := range details {
		ec2TypeNames = append(ec2TypeNames, awsRDSClassToEC2Type(className))
	}
	ec2Specs, ec2Err := handler.fetchAwsEC2InstanceTypeSpecs(ec2TypeNames)
	if ec2Err != nil {
		cblogger.Warnf("AWS DBSpec: EC2 DescribeInstanceTypes cross-query failed, VCpu/MemSizeMiB will be marked unavailable: %v", ec2Err)
		ec2Specs = nil
	}
	return requestedEngine, details, ec2Specs, nil
}

func (handler *AwsRDBMSHandler) ListDBSpec(dbEngine string) ([]*irs.DBSpecInfo, error) {
	cblogger.Debug("AWS RDS ListDBSpec() called")
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "ListDBSpec", "DescribeOrderableDBInstanceOptions()+EC2.DescribeInstanceTypes()")
	start := call.Start()

	requestedEngine, details, ec2Specs, err := handler.listDBSpecDetails(dbEngine)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		LoggingError(hiscallInfo, err)
		return nil, err
	}

	classNames := make([]string, 0, len(details))
	for className := range details {
		classNames = append(classNames, className)
	}
	sort.Strings(classNames)

	infoList := make([]*irs.DBSpecInfo, 0, len(classNames))
	for _, className := range classNames {
		infoList = append(infoList, handler.buildAwsDBSpecInfo(requestedEngine, className, details[className], ec2Specs))
	}
	// RDS-only classes with no EC2 type (e.g. db.x2g.*) carry no vCPU/memory: drop them from
	// the list, as GetDBSpec still returns them with the reason in DataSourceNotes.
	infoList = irs.FilterDBSpecsWithNoData(infoList)

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))
	return infoList, nil
}

func (handler *AwsRDBMSHandler) GetDBSpec(dbEngine string, name string) (irs.DBSpecInfo, error) {
	cblogger.Debug("AWS RDS GetDBSpec() called")
	hiscallInfo := GetCallLogScheme(handler.Region, call.RDBMS, "GetDBSpec", "DescribeOrderableDBInstanceOptions()+EC2.DescribeInstanceTypes()")
	start := call.Start()

	requestedEngine, details, ec2Specs, err := handler.listDBSpecDetails(dbEngine)
	if err != nil {
		hiscallInfo.ElapsedTime = call.Elapsed(start)
		LoggingError(hiscallInfo, err)
		return irs.DBSpecInfo{}, err
	}
	detail, ok := details[name]
	if !ok {
		err := fmt.Errorf("DBSpec '%s' not found for engine '%s'", name, requestedEngine)
		LoggingError(hiscallInfo, err)
		return irs.DBSpecInfo{}, err
	}

	hiscallInfo.ElapsedTime = call.Elapsed(start)
	calllogger.Info(call.String(hiscallInfo))
	return *handler.buildAwsDBSpecInfo(requestedEngine, name, detail, ec2Specs), nil
}

func (handler *AwsRDBMSHandler) fetchAwsOrderableOptionsRaw(dbEngine string, dbInstanceClass string) ([]*rds.OrderableDBInstanceOption, error) {
	requestedEngine, err := irs.NormalizeRDBMSEngine(dbEngine)
	if err != nil {
		return nil, err
	}
	allEngineNames := []awsRDBMSEngine{
		{"mysql", "mysql"},
		{"mariadb", "mariadb"},
		{"postgresql", "postgres"},
	}
	var awsEngineName string
	for _, eng := range allEngineNames {
		if eng.cbName == requestedEngine {
			awsEngineName = eng.awsName
			break
		}
	}
	if awsEngineName == "" {
		return nil, fmt.Errorf("DBEngine '%s' is not supported by AWS RDS", requestedEngine)
	}

	options, err := handler.fetchAwsOrderableOptions(awsEngineName, dbInstanceClass)
	if err != nil {
		return nil, err
	}
	if dbInstanceClass != "" && len(options) == 0 {
		return nil, fmt.Errorf("DBSpec '%s' not found for engine '%s'", dbInstanceClass, requestedEngine)
	}
	return options, nil
}

func (handler *AwsRDBMSHandler) ListOrgDBSpec(dbEngine string) (string, error) {
	options, err := handler.fetchAwsOrderableOptionsRaw(dbEngine, "")
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(options)
	if err != nil {
		return "", fmt.Errorf("failed to marshal raw OrderableDBInstanceOption list: %w", err)
	}
	return string(b), nil
}

func (handler *AwsRDBMSHandler) GetOrgDBSpec(dbEngine string, name string) (string, error) {
	options, err := handler.fetchAwsOrderableOptionsRaw(dbEngine, name)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(options)
	if err != nil {
		return "", fmt.Errorf("failed to marshal raw OrderableDBInstanceOption: %w", err)
	}
	return string(b), nil
}
