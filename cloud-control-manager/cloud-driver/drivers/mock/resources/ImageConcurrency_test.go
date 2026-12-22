package resources

import (
	"fmt"
	"sync"
	"testing"

	irs "github.com/cloud-barista/cb-spider/cloud-control-manager/cloud-driver/interfaces/resources"
)

// TestImageHandlerConcurrentAccess checks that concurrent create, list and delete calls on the
// shared image map do not race (run with -race) and leave a consistent list.
func TestImageHandlerConcurrentAccess(t *testing.T) {
	mockName := "concurrency-test"
	PrepareVMImage(mockName)
	PrepareVMSpec(mockName)
	handler := &MockImageHandler{MockName: mockName}
	specHandler := &MockVMSpecHandler{MockName: mockName}
	before, _ := handler.ListImage()

	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			name := fmt.Sprintf("img-%d", i)
			if _, err := handler.CreateImage(irs.ImageReqInfo{IId: irs.IID{NameId: name}}); err != nil {
				t.Error(err)
			}
			if _, err := handler.ListImage(); err != nil {
				t.Error(err)
			}
			if _, err := specHandler.ListVMSpec(); err != nil {
				t.Error(err)
			}
			if ok, err := handler.DeleteImage(irs.IID{SystemId: name}); !ok || err != nil {
				t.Errorf("DeleteImage(%s) = %v, %v", name, ok, err)
			}
		}(i)
	}
	wg.Wait()

	after, _ := handler.ListImage()
	if len(after) != len(before) {
		t.Fatalf("got %d images after create and delete, want %d", len(after), len(before))
	}
}
