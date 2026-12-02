// Package mock links the MOCK driver into SpiderLib. Import it for its side effect:
//
//	import _ "github.com/cloud-barista/cb-spider/spiderlib/provider/mock"
//
// It is an in-process emulator for tests and examples and keeps its fake resources in memory.
package mock

import (
	drv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/mock"
	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	"github.com/cloud-barista/cb-spider/spiderlib"
)

// Name is the provider name to pass to spiderlib.New.
const Name = "MOCK"

func init() {
	spiderlib.Register(Name, func() idrv.CloudDriver { return new(drv.MockDriver) })
}
