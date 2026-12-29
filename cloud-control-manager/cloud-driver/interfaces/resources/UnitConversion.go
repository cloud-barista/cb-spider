package resources

import (
	"fmt"
	"math"
	"strconv"
)

// ConvertMiBToGB converts a MiB string to a GB string (int string).
func ConvertMiBToGB(mibStr string) (string, error) {
	mib, err := strconv.Atoi(mibStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid MiB value: %v", err)
	}
	return ConvertMiBToGBInt64(int64(mib)), nil
}

// ConvertMiBToGBInt64 converts MiB (int64) to a GB string (int string).
// Uses rounding to avoid systematic undercount (e.g. 22888 MiB → 23.997 GB → 24, not 23).
func ConvertMiBToGBInt64(mib int64) string {
	gb := int64(math.Round(float64(mib) / 1024.0 * 1.073741824))
	return strconv.FormatInt(gb, 10)
}

// ConvertGBToMiB converts a GB string to a MiB string (int string).
func ConvertGBToMiB(gbStr string) (string, error) {
	gb, err := strconv.Atoi(gbStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid GB value: %v", err)
	}
	return ConvertGBToMiBInt64(int64(gb)), nil
}

// ConvertGBToMiBInt64 converts GB (int64) to a MiB string (int string).
func ConvertGBToMiBInt64(gb int64) string {
	mib := int(float64(gb) / 1.073741824 * 1024.0)
	return strconv.Itoa(mib)
}

// ConvertGiBToGB converts a GiB string to a GB string (int string).
func ConvertGiBToGB(gibStr string) (string, error) {
	gib, err := strconv.Atoi(gibStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid GiB value: %v", err)
	}
	return ConvertGiBToGBInt64(int64(gib)), nil
}

// ConvertGiBToGBInt64 converts GiB (int64) to a GB string (int string).
func ConvertGiBToGBInt64(gib int64) string {
	gb := int(float64(gib) * 1.073741824)
	return strconv.Itoa(gb)
}

// ConvertGiBToMiB converts a GiB string to a MiB string (int string).
func ConvertGiBToMiB(gibStr string) (string, error) {
	gib, err := strconv.Atoi(gibStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid GiB value: %v", err)
	}
	return ConvertGiBToMiBInt64(int64(gib)), nil
}

// ConvertGiBToMiBInt64 converts GiB (int64) to a MiB string (int string).
func ConvertGiBToMiBInt64(gib int64) string {
	mib := int(gib * 1024)
	return strconv.Itoa(mib)
}

// ConvertByteToMiB converts a Byte string to a MiB string (int string).
func ConvertByteToMiB(byteStr string) (string, error) {
	byteValue, err := strconv.Atoi(byteStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid Byte value: %v", err)
	}
	return ConvertByteToMiBInt64(int64(byteValue)), nil
}

// ConvertByteToMiBInt64 converts Byte (int64) to a MiB string (int string).
func ConvertByteToMiBInt64(byteValue int64) string {
	mib := int(byteValue / (1024 * 1024))
	return strconv.Itoa(mib)
}

// ConvertByteToGB converts a Byte string to a GB string (int string).
func ConvertByteToGB(byteStr string) (string, error) {
	byteValue, err := strconv.Atoi(byteStr)
	if err != nil {
		return "-1", fmt.Errorf("invalid Byte value: %v", err)
	}
	return ConvertByteToGBInt64(int64(byteValue)), nil
}

// ConvertByteToGBInt64 converts Byte (int64) to a GB string (int string).
func ConvertByteToGBInt64(byteValue int64) string {
	gb := int(byteValue / (1000 * 1000 * 1000))
	return strconv.Itoa(gb)
}

// Disk sizes: drivers report disk sizes in GiB (2^30 bytes), the unit the CSPs use for disks,
// and the Spider server derives the decimal GB (10^9 bytes) value from it.
// "-1" means the CSP does not provide the value and "0" means the CSP provides the field
// but no value (or 0); both are kept as they are by the conversions below.

const bytesPerGiB = 1024 * 1024 * 1024

// ConvertDiskSizeGiBToGB converts a disk size in GiB (string) to decimal GB (int string), rounded.
// "-1" and "0" are kept; an empty or invalid value is returned as "-1".
func ConvertDiskSizeGiBToGB(gib string) string {
	return ConvertSizeGiBToGB(gib)
}

// ConvertSizeGiBToGB converts a size in GiB (string) to decimal GB (int string), rounded.
// "-1" and "0" are kept; an empty or invalid value is returned as "-1".
func ConvertSizeGiBToGB(gib string) string {
	gibValue, err := strconv.ParseFloat(gib, 64)
	if err != nil || gibValue < 0 {
		return "-1"
	}
	return strconv.FormatInt(int64(math.Round(gibValue*1.073741824)), 10)
}

// FillImageDiskSizeGB sets OSDiskSizeGB from OSDiskSizeGiB; an empty OSDiskSizeGiB is set to "-1".
func FillImageDiskSizeGB(info *ImageInfo) {
	if info == nil {
		return
	}
	if info.OSDiskSizeGiB == "" {
		info.OSDiskSizeGiB = "-1"
	}
	info.OSDiskSizeGB = ConvertDiskSizeGiBToGB(info.OSDiskSizeGiB)
}

// FillVMSpecDiskSizeGB sets DiskSizeGB from DiskSizeGiB; an empty DiskSizeGiB is set to "-1".
func FillVMSpecDiskSizeGB(info *VMSpecInfo) {
	if info == nil {
		return
	}
	if info.DiskSizeGiB == "" {
		info.DiskSizeGiB = "-1"
	}
	info.DiskSizeGB = ConvertDiskSizeGiBToGB(info.DiskSizeGiB)
}

// GPU memory sizes: drivers report them in GiB (2^30 bytes), the unit of the GPU vendor sizes
// (A100 40GB = 40 GiB) and of the CSP values (AWS MiB, Alibaba GiB, IBM GiB), and the Spider server
// derives the decimal GB (10^9 bytes) values from them. "-1" and "0" mean the same as for disk sizes.

// FillVMSpecGpuMemSizeGB sets MemSizeGB and TotalMemSizeGB of the Gpu and Accelerator lists from their GiB values;
// an empty GiB value is set to "-1".
func FillVMSpecGpuMemSizeGB(info *VMSpecInfo) {
	if info == nil {
		return
	}
	fill := func(gib, gb *string) {
		if *gib == "" {
			*gib = "-1"
		}
		*gb = ConvertSizeGiBToGB(*gib)
	}
	for i := range info.Gpu {
		fill(&info.Gpu[i].MemSizeGiB, &info.Gpu[i].MemSizeGB)
		fill(&info.Gpu[i].TotalMemSizeGiB, &info.Gpu[i].TotalMemSizeGB)
	}
	for i := range info.Accelerator {
		fill(&info.Accelerator[i].MemSizeGiB, &info.Accelerator[i].MemSizeGB)
		fill(&info.Accelerator[i].TotalMemSizeGiB, &info.Accelerator[i].TotalMemSizeGB)
	}
}

// FillVMSpecSizeGB sets the decimal GB values of a VMSpecInfo (DiskSizeGB and the GPU memory sizes) from its GiB values.
// The Spider server calls it for the VMSpec APIs. PriceInfo drivers call it after building the VMSpecInfo of a product,
// before applying their filters, since the server does not parse the PriceInfo result.
func FillVMSpecSizeGB(info *VMSpecInfo) {
	FillVMSpecDiskSizeGB(info)
	FillVMSpecGpuMemSizeGB(info)
}

// ConvertByteToGiBCeil converts bytes to GiB (int string), rounded up so that a minimum size is not undercut.
func ConvertByteToGiBCeil(byteValue int64) string {
	if byteValue <= 0 {
		return "0"
	}
	return strconv.FormatInt((byteValue+bytesPerGiB-1)/bytesPerGiB, 10)
}

// ConvertMiBToGiBInt64 converts MiB to GiB (int string), rounded.
func ConvertMiBToGiBInt64(mib int64) string {
	if mib <= 0 {
		return "0"
	}
	return strconv.FormatInt(int64(math.Round(float64(mib)/1024.0)), 10)
}

// ConvertDecimalGBToGiBInt64 converts decimal GB (10^9 bytes) to GiB (int string), rounded.
// Used for local NVMe disks that CSPs publish in decimal GB (e.g. 75 GB -> 70 GiB).
func ConvertDecimalGBToGiBInt64(gb int64) string {
	if gb <= 0 {
		return "0"
	}
	return strconv.FormatInt(int64(math.Round(float64(gb)/1.073741824)), 10)
}
