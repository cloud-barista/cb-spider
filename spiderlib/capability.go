package spiderlib

import (
	"fmt"
	"strings"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
)

// emulatedVPC / emulatedSG list providers whose VPCs / security groups exist only in
// CB-Spider's local store (DB or files). Their clients return ErrNotSupportedInLibrary.
var emulatedVPC = map[string]bool{"KTCLASSIC": true}
var emulatedSG = map[string]bool{"KT": true, "KTCLASSIC": true}

func checkEmulated(table map[string]bool, provider, resource string) error {
	if table[provider] {
		return fmt.Errorf("%w: %s %s is emulated with CB-Spider's local store", ErrNotSupportedInLibrary, provider, resource)
	}
	return nil
}

// noNativeKeyPair lists providers whose key pairs exist only in CB-Spider's local store.
var noNativeKeyPair = map[string]bool{"GCP": true, "ORACLE": true}

// DriverFor returns a new, unconnected driver instance of a registered provider (nil if not
// registered); e.g. to read GetDriverCapability() before connecting.
func DriverFor(provider string) idrv.CloudDriver {
	f, ok := lookupProvider(provider)
	if !ok {
		return nil
	}
	return f()
}

// LibraryNotes describes the library-mode rules of a provider in one line. It is built from the
// same tables VM.Start and the clients use, so documentation and behavior share one source.
func LibraryNotes(provider string) string {
	p := normalizeProvider(provider)
	var notes []string
	if noNativeKeyPair[p] {
		notes = append(notes, "KeyPair not supported (local store only)")
	}
	if publicKeyRequired[p] {
		n := "VM.Start needs `PublicKey`"
		if p == "GCP" {
			n += " and `VMUserId`"
		}
		notes = append(notes, n)
	}
	if emulatedVPC[p] {
		notes = append(notes, "VPC not supported (emulated)")
	}
	if noEmulatedNetwork[p] {
		notes = append(notes, "SecurityGroup not supported (emulated); VM.Start without SGs and Public IP")
	}
	if !startSupported[p] {
		notes = append(notes, "VM.Start not available yet")
	}
	if len(notes) == 0 {
		return "—"
	}
	return strings.Join(notes, "; ")
}
