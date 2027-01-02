package resources

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	idrv "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces"
	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
	"github.com/sirupsen/logrus"
	"google.golang.org/api/compute/v1"
	"google.golang.org/api/option"
)

// fakeGCPZones serves a region with two zones (r-a, r-b). Zone r-b holds one RUNNING VM.
// failZoneB makes the instance list of zone r-b fail. It records instances.get calls.
func fakeGCPZones(t *testing.T, failZoneB bool) (*GCPVMHandler, *[]string) {
	t.Helper()
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	var mu sync.Mutex
	var gets []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		switch {
		case strings.HasSuffix(p, "/projects/p/regions/r"):
			_, _ = w.Write([]byte(`{"name":"r","selfLink":"https://x/projects/p/regions/r"}`))
		case strings.HasSuffix(p, "/projects/p/zones"):
			_, _ = w.Write([]byte(`{"items":[{"name":"r-a","status":"UP"},{"name":"r-b","status":"UP"}]}`))
		case strings.HasSuffix(p, "/zones/r-a/instances"):
			_, _ = w.Write([]byte(`{"items":[]}`))
		case strings.HasSuffix(p, "/zones/r-b/instances"):
			if failZoneB {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte(`{"error":{"code":500,"message":"backend error"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"items":[{"name":"vm-b","status":"RUNNING","zone":"https://x/projects/p/zones/r-b"}]}`))
		case strings.Contains(p, "/instances/"):
			mu.Lock()
			gets = append(gets, p)
			mu.Unlock()
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
		default:
			t.Errorf("unexpected request %s", p)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
	if err != nil {
		t.Fatal(err)
	}
	return &GCPVMHandler{
		Region:     idrv.RegionInfo{Region: "r", Zone: "r-a"},
		Ctx:        context.Background(),
		Client:     svc,
		Credential: idrv.CredentialInfo{ProjectID: "p"},
	}, &gets
}

func TestListVMStatusUsesListedStatusInEveryZone(t *testing.T) {
	h, gets := fakeGCPZones(t, false)
	list, err := h.ListVMStatus()
	if err != nil {
		t.Fatalf("ListVMStatus failed: %v", err)
	}
	if len(list) != 1 || list[0].IId.SystemId != "vm-b" || list[0].VmStatus != irs.Running {
		t.Fatalf("got %+v, want vm-b Running", list)
	}
	if len(*gets) != 0 {
		t.Errorf("ListVMStatus called instances.get: %v", *gets)
	}
}

func TestVMListsFailWhenAZoneCannotBeListed(t *testing.T) {
	h, _ := fakeGCPZones(t, true)
	if list, err := h.ListVMStatus(); err == nil {
		t.Errorf("ListVMStatus: got %d items and no error, want an error", len(list))
	}
	if list, err := h.ListVM(); err == nil {
		t.Errorf("ListVM: got %d items and no error, want an error", len(list))
	}
	if list, err := h.ListIID(); err == nil {
		t.Errorf("ListIID: got %d items and no error, want an error", len(list))
	}
}

// TestListVMReadsBootDiskInVMZone: a VM in zone r-b (not the connection zone r-a). The boot disk
// must be read in r-b. When that read fails the VM keeps a LookupError in its KeyValueList; when the
// disk is gone (404, e.g. the VM is being deleted) the root disk fields are left empty without one.
func TestListVMReadsBootDiskInVMZone(t *testing.T) {
	if cblogger == nil {
		cblogger = logrus.New()
	}
	if calllogger == nil {
		calllogger = logrus.New()
	}
	for _, diskStatus := range []int{http.StatusOK, http.StatusNotFound, http.StatusInternalServerError} {
		diskOK := diskStatus == http.StatusOK
		var mu sync.Mutex
		var diskGets []string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			p := r.URL.Path
			switch {
			case strings.HasSuffix(p, "/projects/p/regions/r"):
				_, _ = w.Write([]byte(`{"name":"r","selfLink":"https://x/projects/p/regions/r"}`))
			case strings.HasSuffix(p, "/projects/p/zones"):
				_, _ = w.Write([]byte(`{"items":[{"name":"r-a","status":"UP"},{"name":"r-b","status":"UP"}]}`))
			case strings.HasSuffix(p, "/zones/r-a/instances"):
				_, _ = w.Write([]byte(`{"items":[]}`))
			case strings.HasSuffix(p, "/zones/r-b/instances"):
				_, _ = w.Write([]byte(`{"items":[{"name":"vm-b","status":"RUNNING","zone":"https://x/projects/p/zones/r-b",` +
					`"machineType":"https://x/projects/p/zones/r-b/machineTypes/e2-small",` +
					`"networkInterfaces":[{"name":"nic0","network":"https://x/projects/p/global/networks/n","subnetwork":"https://x/projects/p/regions/r/subnetworks/s"}],` +
					`"disks":[{"boot":true,"source":"https://x/projects/p/zones/r-b/disks/d1"}]}]}`))
			case strings.Contains(p, "/disks/"):
				mu.Lock()
				diskGets = append(diskGets, p)
				mu.Unlock()
				if !strings.Contains(p, "/zones/r-b/disks/d1") {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"error":{"code":404,"message":"disk not found"}}`))
					return
				}
				if !diskOK {
					w.WriteHeader(diskStatus)
					_, _ = fmt.Fprintf(w, `{"error":{"code":%d,"message":"disk error"}}`, diskStatus)
					return
				}
				_, _ = w.Write([]byte(`{"name":"d1","sizeGb":"10","type":"https://x/projects/p/zones/r-b/diskTypes/pd-standard"}`))
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":{"code":404,"message":"not found"}}`))
			}
		}))
		svc, err := compute.NewService(context.Background(), option.WithEndpoint(srv.URL+"/"), option.WithHTTPClient(srv.Client()))
		if err != nil {
			t.Fatal(err)
		}
		h := &GCPVMHandler{Region: idrv.RegionInfo{Region: "r", Zone: "r-a"}, Ctx: context.Background(), Client: svc, Credential: idrv.CredentialInfo{ProjectID: "p"}}

		list, err := h.ListVM()
		srv.Close()
		if err != nil || len(list) != 1 {
			t.Fatalf("diskOK=%v: ListVM got %d items, err %v", diskOK, len(list), err)
		}
		vm := list[0]
		lookupErr := ""
		for _, kv := range vm.KeyValueList {
			if kv.Key == vmLookupErrorKey {
				lookupErr = kv.Value
			}
		}
		if len(diskGets) == 0 || !strings.Contains(diskGets[0], "/zones/r-b/disks/d1") {
			t.Errorf("diskOK=%v: boot disk read at %v, want zone r-b", diskOK, diskGets)
		}
		if diskOK {
			if vm.RootDiskSizeGiB != "10" || vm.RootDiskType != "pd-standard" || lookupErr != "" {
				t.Errorf("diskOK: got size %q type %q LookupError %q", vm.RootDiskSizeGiB, vm.RootDiskType, lookupErr)
			}
		} else if diskStatus == http.StatusNotFound {
			if vm.RootDiskSizeGiB != "" || lookupErr != "" {
				t.Errorf("disk gone: got size %q, LookupError %q; want empty size and no LookupError", vm.RootDiskSizeGiB, lookupErr)
			}
		} else if vm.RootDiskSizeGiB != "" || lookupErr == "" {
			t.Errorf("disk fails: got size %q, LookupError %q; want empty size and a LookupError", vm.RootDiskSizeGiB, lookupErr)
		}
	}
}
