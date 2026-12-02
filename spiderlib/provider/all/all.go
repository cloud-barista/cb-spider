// Package all links every real CSP driver into SpiderLib (the mock provider is not included).
// It is convenient but makes binaries large; prefer importing only the providers you use.
package all

import (
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/alibaba"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/aws"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/azure"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/gcp"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/ibm"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/kt"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/ktclassic"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/ncp"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/nhn"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/openstack"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/oracle"
	_ "github.com/cloud-barista/cb-spider/spiderlib/provider/tencent"
)
