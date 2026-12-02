// Package kt links the KT driver into SpiderLib. Import it for its side effect:
//
//	import _ "github.com/cloud-barista/cb-spider/spiderlib/provider/kt"
package kt

import (
	drv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/spiderlib"
)

// Name is the provider name to pass to spiderlib.New.
const Name = "KT"

func init() {
	spiderlib.Register(Name, func() idrv.CloudDriver { return new(drv.KTCloudVpcDriver) })
}
