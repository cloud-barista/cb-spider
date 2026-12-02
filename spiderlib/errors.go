package spiderlib

import (
	"errors"
	"fmt"
	"strings"

	cdcom "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/common"
	ktstore "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/drivers/kt/resources/info_manager/store"
)

// ErrNotSupportedInLibrary reports a feature that SpiderLib does not provide because the
// driver would need a MetaDB or local store to emulate it (see the package principles).
var ErrNotSupportedInLibrary = errors.New("spiderlib: not supported in library mode")

// ErrProviderNotRegistered reports a provider whose spiderlib/provider/<csp> package is not imported.
var ErrProviderNotRegistered = errors.New("spiderlib: provider not registered")

// wrapErr maps driver errors caused by a missing local store to ErrNotSupportedInLibrary.
func wrapErr(err error) error {
	if err == nil {
		return nil
	}
	// drivers often re-format errors with %v, so match the message as well as the chain
	msg := err.Error()
	if errors.Is(err, cdcom.ErrKeyStoreNotRegistered) || errors.Is(err, ktstore.ErrStoreNotRegistered) ||
		strings.Contains(msg, cdcom.ErrKeyStoreNotRegistered.Error()) ||
		strings.Contains(msg, ktstore.ErrStoreNotRegistered.Error()) {
		return fmt.Errorf("%w: %v", ErrNotSupportedInLibrary, err)
	}
	return err
}
