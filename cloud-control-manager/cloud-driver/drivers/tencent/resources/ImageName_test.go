package resources

import (
	"testing"

	cvm "github.com/tencentcloud/tencentcloud-sdk-go/tencentcloud/cvm/v20170312"
)

// The image Name is the image ID, the same as the IId.
func TestExtractImageDescribeInfoName(t *testing.T) {
	s := func(v string) *string { return &v }
	info := ExtractImageDescribeInfo(&cvm.Image{
		ImageId:      s("img-487zeit5"),
		ImageName:    s("Ubuntu Server 22.04 LTS 64bit"),
		OsName:       s("Ubuntu Server 22.04 LTS 64bit"),
		Platform:     s("Ubuntu"),
		Architecture: s("x86_64"),
		ImageState:   s("NORMAL"),
	})
	if info.Name != "img-487zeit5" || info.IId.SystemId != info.Name || info.IId.NameId != info.Name {
		t.Errorf("Name = %q, IId = %+v, want the image ID", info.Name, info.IId)
	}
}
