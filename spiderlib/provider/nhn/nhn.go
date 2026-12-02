// Package nhn links the NHN driver into SpiderLib. Import it for its side effect:
//
//	import _ "github.com/cloud-barista/cb-spider/spiderlib/provider/nhn"
package nhn

import (
	drv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/nhn"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/spiderlib"
)

// Name is the provider name to pass to spiderlib.New.
const Name = "NHN"

func init() {
	spiderlib.Register(Name, func() idrv.CloudDriver { return new(drv.NhnCloudDriver) })
}
