package services

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"MSMP/server/config"

	"github.com/vmware/govmomi"
	"github.com/vmware/govmomi/object"
	"github.com/vmware/govmomi/simulator"
	"github.com/vmware/govmomi/vim25"
	"github.com/vmware/govmomi/vim25/types"
)

func TestPVEBackupProbeReadsArchivesAndPreservesUncertainty(t *testing.T) {
	if config.C == nil {
		config.C = &config.Config{}
		t.Cleanup(func() { config.C = nil })
	}
	now := time.Now().UTC()
	var partial atomic.Bool
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api2/json/cluster/resources", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"type":"node","node":"n","status":"online"},{"type":"qemu","name":"A","vmid":100},{"type":"lxc","name":"B","vmid":101},{"type":"qemu","name":"C","vmid":102},{"type":"qemu","name":"D","vmid":103,"template":1}]}`))
	})
	mux.HandleFunc("GET /api2/json/nodes/n/storage", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("content") != "backup" {
			t.Error("storage discovery must request backup content")
		}
		_, _ = w.Write([]byte(`{"data":[{"storage":"local","active":1},{"storage":"pbs","active":1}]}`))
	})
	mux.HandleFunc("GET /api2/json/nodes/n/storage/local/content", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"data": []map[string]any{
			{"volid": "local:backup/vzdump-qemu-100-old.vma", "vmid": "100", "ctime": now.Add(-96 * time.Hour).Unix()},
			{"volid": "local:backup/vzdump-qemu-100-new.vma", "vmid": "100", "ctime": now.Add(-time.Hour).Unix()},
			{"volid": "local:backup/ct/101/backup", "ctime": now.Add(-48 * time.Hour).Unix()},
			{"volid": "local:disk", "vmid": 102, "ctime": now.Unix(), "content": "images"},
		}})
	})
	mux.HandleFunc("GET /api2/json/nodes/n/storage/pbs/content", func(w http.ResponseWriter, r *http.Request) {
		if partial.Load() {
			http.Error(w, "denied", http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"data":[]}`))
	})
	s := httptest.NewServer(mux)
	defer s.Close()
	c := &PVEClient{baseURL: s.URL}
	for _, incomplete := range []bool{false, true} {
		partial.Store(incomplete)
		report, err := c.ProbeBackups(t.Context(), 24)
		if err != nil {
			t.Fatal(err)
		}
		stale, missing := "stale", "missing"
		if incomplete {
			stale, missing = "unknown", "unknown"
		}
		if len(report.Items) != 3 || report.Items[0].Status != "fresh" || report.Items[0].ID != "100" ||
			report.Items[1].Status != stale || report.Items[1].LastBackupAt == nil || report.Items[2].Status != missing ||
			(len(report.Warnings) != 0) != incomplete {
			t.Fatalf("unexpected archive report: %+v", report)
		}
	}
}

func TestESXiBackupProbeUsesCompletedJobMarker(t *testing.T) {
	simulator.Test(func(ctx context.Context, client *vim25.Client) {
		manager := VSphereManager{client: &govmomi.Client{Client: client}}
		report, err := manager.ProbeBackups(ctx, 24)
		if err != nil || len(report.Items) < 2 {
			t.Fatalf("inventory: %+v, %v", report, err)
		}
		id := report.Items[0].ID
		vm := object.NewVirtualMachine(client, types.ManagedObjectReference{Type: "VirtualMachine", Value: id})
		for _, tc := range []struct{ marker, status string }{
			{time.Now().Add(-48 * time.Hour).Format(time.RFC3339), "stale"},
			{time.Now().Add(-time.Hour).Format(time.RFC3339), "fresh"},
			{"invalid", "unknown"}, {time.Now().Add(time.Hour).Format(time.RFC3339), "unknown"},
		} {
			task, err := vm.Reconfigure(ctx, types.VirtualMachineConfigSpec{
				ExtraConfig: []types.BaseOptionValue{&types.OptionValue{Key: vmBackupMarker, Value: tc.marker}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := task.Wait(ctx); err != nil {
				t.Fatal(err)
			}
			report, err = manager.ProbeBackups(ctx, 24)
			if err != nil || report.Items[0].ID != id || report.Items[0].Status != tc.status || report.Items[1].Status != "unknown" {
				t.Fatalf("marker %q: %+v, %v", tc.marker, report, err)
			}
		}
	}, simulator.ESX(), simulator.VPX())
}
