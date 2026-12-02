package spiderlib

import (
	"sort"
	"strings"
	"sync"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

// DriverFactory returns a new cloud driver instance of one provider.
type DriverFactory func() idrv.CloudDriver

var (
	registryMu sync.RWMutex
	registry   = map[string]DriverFactory{}
)

// Register makes a provider's driver available to [New]. It is called from the init
// function of each spiderlib/provider/<csp> package; applications normally only import
// those packages. Provider names are case-insensitive.
func Register(provider string, factory DriverFactory) {
	registryMu.Lock()
	defer registryMu.Unlock()
	registry[normalizeProvider(provider)] = factory
}

// Providers returns the names of the registered providers, sorted.
func Providers() []string {
	registryMu.RLock()
	defer registryMu.RUnlock()
	names := make([]string, 0, len(registry))
	for name := range registry {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func lookupProvider(provider string) (DriverFactory, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	f, ok := registry[normalizeProvider(provider)]
	return f, ok
}

func normalizeProvider(provider string) string {
	return strings.ToUpper(strings.TrimSpace(provider))
}
