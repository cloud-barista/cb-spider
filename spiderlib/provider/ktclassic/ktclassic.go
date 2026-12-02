// Package ktclassic links the KTCLASSIC driver into SpiderLib. Import it for its side effect:
//
//	import _ "github.com/cloud-barista/cb-spider/spiderlib/provider/ktclassic"
package ktclassic

import (
	drv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/ktclassic"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/spiderlib"
)

// Name is the provider name to pass to spiderlib.New.
const Name = "KTCLASSIC"

func init() {
	spiderlib.Register(Name, func() idrv.CloudDriver { return new(drv.KtCloudDriver) })
}
