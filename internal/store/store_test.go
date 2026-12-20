package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestF31_AtomicSaveSyncsFileBeforeRenameAndDirAfterRename(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%q): %v", dir, err)
	}

	var events []string
	var syncedDir string
	st.SetPersistHooks(PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			events = append(events, "write")
			_, err := f.Write(data)
			return err
		},
		FileSync: func(f *os.File) error {
			events = append(events, "file_sync")
			return f.Sync()
		},
		Rename: func(oldPath, newPath string) error {
			events = append(events, "rename")
			return os.Rename(oldPath, newPath)
		},
		DirSync: func(d string) error {
			events = append(events, "dir_sync")
			syncedDir = d
			return defaultSyncDir(d)
		},
	})

	created, err := st.CreateBin(Bin{
		Name:           "Oakwood Bin",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2},
		MaxAccounts:    8,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	wantOrder := []string{"write", "file_sync", "rename", "dir_sync"}
	if !slices.Equal(events, wantOrder) {
		t.Fatalf("durability call order = %v, want %v", events, wantOrder)
	}
	if syncedDir != dir {
		t.Fatalf("DirSync called on %q, want %q", syncedDir, dir)
	}

	// Simulate restart/reload: fresh Open reads back the persisted Bin cleanly.
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen after save: %v", err)
	}
	got, err := reloaded.GetBin(created.ID)
	if err != nil {
		t.Fatalf("GetBin after reload: %v", err)
	}
	if got.Name != "Oakwood Bin" || got.AccessGroupID != 10 {
		t.Fatalf("reloaded bin mismatch: %+v", got)
	}
}

func TestF31_DirSyncErrorPropagatedAndRollsBackMemory(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	created, err := st.CreateBin(Bin{
		Name:           "Initial Bin",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2},
		MaxAccounts:    8,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	// Inject parent directory fsync error.
	wantErr := errors.New("injected dir fsync EIO")
	st.SetPersistHooks(PersistHooks{
		DirSync: func(string) error {
			return wantErr
		},
	})

	// UpdateBin must propagate the error AND roll back in-memory state.
	_, err = st.UpdateBin(created.ID, func(p *Bin) error {
		p.Name = "Mutated Name"
		return nil
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("UpdateBin error = %v, want %v", err, wantErr)
	}
	got, err := st.GetBin(created.ID)
	if err != nil {
		t.Fatalf("GetBin: %v", err)
	}
	if got.Name != "Initial Bin" {
		t.Fatalf("expected in-memory bin name rolled back to %q, got %q", "Initial Bin", got.Name)
	}

	// CreateBin must also propagate dirSync error and roll back memory.
	_, err = st.CreateBin(Bin{Name: "Second Bin", AccessGroupID: 20})
	if !errors.Is(err, wantErr) {
		t.Fatalf("CreateBin error = %v, want %v", err, wantErr)
	}
	if len(st.ListBins()) != 1 {
		t.Fatalf("expected in-memory bin count still 1 after failed dirSync, got %d", len(st.ListBins()))
	}
}

func TestF27_RecordAuditAndContentionRollbackOnPersistFailure(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	bin, err := st.CreateBin(Bin{
		Name:           "Oakwood",
		AccessGroupID:  10,
		ManagerUserIDs: []int{2},
		MaxAccounts:    8,
	})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}

	// Record one valid audit entry first.
	if err := st.RecordAudit(AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   2,
		ActorUsername: "sarah",
		Action:        "bin.initial",
		Target:        "Oakwood",
		Detail:        "Saved cleanly",
	}); err != nil {
		t.Fatalf("initial RecordAudit: %v", err)
	}

	// Inject a write failure before rename so disk remains unchanged.
	writeErr := errors.New("disk full ENOSPC")
	st.SetPersistHooks(PersistHooks{
		WriteFile: func(*os.File, []byte) error {
			return writeErr
		},
	})

	// 1. RecordAudit must return the persistence error AND roll back memory so
	//    in-memory audit state matches disk!
	err = st.RecordAudit(AuditEntry{
		BinID:         bin.ID,
		ActorUserID:   2,
		ActorUsername: "sarah",
		Action:        "member.update",
		Target:        "maya",
		Detail:        "Must not remain in memory on write failure",
	})
	if !errors.Is(err, writeErr) {
		t.Fatalf("RecordAudit error = %v, want %v", err, writeErr)
	}
	memAudits := st.ListAudit(bin.ID, 10)
	if len(memAudits) != 1 || memAudits[0].Action != "bin.initial" {
		t.Fatalf("expected in-memory audit log rolled back to initial entry, got %+v", memAudits)
	}

	// 2. RecordBinContentionSample must also return error and roll back memory.
	now := time.Date(2026, 7, 10, 12, 0, 0, 0, time.UTC)
	if err := st.RecordBinContentionSample(bin.ID, now, 4, 2, 4, 2); !errors.Is(err, writeErr) {
		t.Fatalf("RecordBinContentionSample error = %v, want %v", err, writeErr)
	}
	gotBin, err := st.GetBin(bin.ID)
	if err != nil {
		t.Fatalf("GetBin: %v", err)
	}
	if gotBin.Contention.PeakStreams7d != 0 || len(gotBin.Contention.Samples) != 0 {
		t.Fatalf("expected contention state rolled back on write failure, got %+v", gotBin.Contention)
	}

	// Verify disk matches memory on reopen.
	reloaded, err := Open(dir)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	if len(reloaded.ListAudit(bin.ID, 10)) != 1 {
		t.Fatalf("expected 1 audit entry on disk, got %+v", reloaded.ListAudit(bin.ID, 10))
	}
}

func TestF30_OpenClassifiesCorruptStateDistinctFromUnavailableDir(t *testing.T) {
	// 1. Corrupt JSON in bins.json -> ErrCorruptState (NOT ErrDataDirUnavailable).
	corruptDir := t.TempDir()
	corruptPath := filepath.Join(corruptDir, "bins.json")
	if err := os.WriteFile(corruptPath, []byte(`{"bins": [invalid json`), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	_, err := Open(corruptDir)
	if err == nil {
		t.Fatalf("expected Open to fail on corrupt bins.json")
	}
	if !errors.Is(err, ErrCorruptState) {
		t.Fatalf("expected ErrCorruptState, got: %v", err)
	}
	if errors.Is(err, ErrDataDirUnavailable) {
		t.Fatalf("corrupt state must NEVER be classified as ErrDataDirUnavailable: %v", err)
	}
	if !strings.Contains(err.Error(), "bins.json") {
		t.Fatalf("expected descriptive path in error, got: %v", err)
	}

	// 2. Unwritable pre-config directory -> ErrDataDirUnavailable (NOT ErrCorruptState).
	var unavailablePath string
	if os.Geteuid() != 0 {
		roParent := t.TempDir()
		if err := os.Chmod(roParent, 0o555); err != nil {
			t.Fatalf("chmod 0555: %v", err)
		}
		defer func() { _ = os.Chmod(roParent, 0o755) }()
		unavailablePath = filepath.Join(roParent, "silo-bins")
	} else {
		// In Linux containers running as uid 0, /sys is mounted read-only (EROFS).
		unavailablePath = "/sys/silo-bins-unavailable-test"
	}

	_, err = Open(unavailablePath)
	if err == nil {
		t.Fatalf("expected Open(%q) to fail on unavailable/read-only directory", unavailablePath)
	}
	if !errors.Is(err, ErrDataDirUnavailable) {
		t.Fatalf("expected ErrDataDirUnavailable for %q, got: %v", unavailablePath, err)
	}
	if errors.Is(err, ErrCorruptState) {
		t.Fatalf("unavailable dir must not be classified as ErrCorruptState: %v", err)
	}
}

func TestWave3F26_CompactJSONBatchUpdateAtomicityAndBackwardCompat(t *testing.T) {
	// 1. Backward compatibility: Open() still loads legacy pretty-printed bins.json.
	legacyDir := t.TempDir()
	legacyPayload := `{
  "bins": [
    {
      "id": "bin_legacy1",
      "name": "Legacy Pretty Bin",
      "access_group_id": 100,
      "manager_user_ids": [2],
      "max_accounts": 6,
      "budget_mode": "oversubscribed"
    }
  ],
  "collections": [],
  "audit": []
}`
	if err := os.WriteFile(filepath.Join(legacyDir, "bins.json"), []byte(legacyPayload), 0o600); err != nil {
		t.Fatalf("write legacy bins.json: %v", err)
	}
	legacyStore, err := Open(legacyDir)
	if err != nil {
		t.Fatalf("Open legacy pretty JSON failed: %v", err)
	}
	gotLegacy, err := legacyStore.GetBin("bin_legacy1")
	if err != nil || gotLegacy.Name != "Legacy Pretty Bin" {
		t.Fatalf("expected legacy bin loaded cleanly, got %+v err=%v", gotLegacy, err)
	}

	// 2. Compact JSON writes significantly fewer bytes than MarshalIndent.
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	var lastWritten []byte
	var syncCalls atomic.Int32
	st.SetPersistHooks(PersistHooks{
		WriteFile: func(f *os.File, data []byte) error {
			lastWritten = slices.Clone(data)
			_, err := f.Write(data)
			return err
		},
		FileSync: func(f *os.File) error {
			syncCalls.Add(1)
			return f.Sync()
		},
	})

	bin, err := st.CreateBin(Bin{Name: "Compact Bin", AccessGroupID: 10, ManagerUserIDs: []int{2}})
	if err != nil {
		t.Fatalf("CreateBin: %v", err)
	}
	for i := 0; i < 4; i++ {
		if _, err := st.CreateCollection(SharedCollection{
			BinID:   bin.ID,
			Title:   fmt.Sprintf("Collection %d", i),
			ItemIDs: []string{"m:1", "m:2", "m:3"},
		}); err != nil {
			t.Fatalf("CreateCollection: %v", err)
		}
	}
	if strings.Contains(string(lastWritten), "\n  ") {
		t.Fatalf("expected compact JSON without pretty-print indentation, got:\n%s", string(lastWritten[:min(200, len(lastWritten))]))
	}
	var decoded State
	if err := json.Unmarshal(lastWritten, &decoded); err != nil {
		t.Fatalf("unmarshal written compact JSON: %v", err)
	}
	pretty, _ := json.MarshalIndent(decoded, "", "  ")
	if len(lastWritten) >= len(pretty) {
		t.Fatalf("expected compact JSON (%d bytes) to be smaller than pretty JSON (%d bytes)", len(lastWritten), len(pretty))
	}

	// 3. BatchUpdate commits multiple cross-entity changes in ONE single fsync.
	syncCalls.Store(0)
	now := time.Now().UTC()
	if err := st.BatchUpdate(func(state *State) error {
		state.Bins[0].Name = "Batch Updated Bin"
		state.Bins[0].UpdatedAt = now
		for i := range state.Collections {
			state.Collections[i].Description = "Batched desc"
		}
		state.UpsertPendingMirrorCleanup(PendingMirrorCleanup{
			BinID:              bin.ID,
			OriginalGroupID:    bin.AccessGroupID,
			CollectionID:       state.Collections[0].ID,
			UserID:             3,
			ProfileID:          "p-3",
			RemoteCollectionID: "rem-99",
			LastError:          "500 upstream",
		})
		state.AppendAudit(AuditEntry{BinID: bin.ID, Action: "batch.test", Target: "all", Detail: "one commit"})
		return nil
	}); err != nil {
		t.Fatalf("BatchUpdate: %v", err)
	}
	if got := syncCalls.Load(); got != 1 {
		t.Fatalf("expected BatchUpdate to perform exactly 1 fsync, got %d", got)
	}

	// 4. ErrNoChange performs ZERO disk writes.
	syncCalls.Store(0)
	if err := st.BatchUpdate(func(state *State) error {
		return ErrNoChange
	}); err != nil {
		t.Fatalf("BatchUpdate ErrNoChange: %v", err)
	}
	if got := syncCalls.Load(); got != 0 {
		t.Fatalf("expected ErrNoChange to perform 0 fsyncs, got %d", got)
	}

	// 5. Rollback safety when FileSync fails mid-BatchUpdate.
	injectedErr := errors.New("injected fsync error")
	st.SetPersistHooks(PersistHooks{
		FileSync: func(f *os.File) error {
			return injectedErr
		},
	})
	err = st.BatchUpdate(func(state *State) error {
		state.Bins[0].Name = "MUST ROLL BACK"
		state.Bins[0].UpdatedAt = now.Add(time.Minute)
		state.AppendAudit(AuditEntry{BinID: bin.ID, Action: "batch.must_rollback", Target: "x"})
		return nil
	})
	if !errors.Is(err, injectedErr) {
		t.Fatalf("expected injected fsync error, got %v", err)
	}
	afterRB, err := st.GetBin(bin.ID)
	if err != nil || afterRB.Name != "Batch Updated Bin" {
		t.Fatalf("expected Bin name rolled back after failed BatchUpdate, got %+v err=%v", afterRB, err)
	}
	if audits := st.ListAudit(bin.ID, 10); len(audits) != 1 || audits[0].Action != "batch.test" {
		t.Fatalf("expected audit log rolled back after failed BatchUpdate, got %+v", audits)
	}
}

func TestWave3F21F26_SecondaryIndexesRevisionMonotonicityAndConcurrency(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}

	b1, err := st.CreateBin(Bin{Name: "Bin One", AccessGroupID: 10, ManagerUserIDs: []int{2}})
	if err != nil {
		t.Fatalf("CreateBin b1: %v", err)
	}
	b2, err := st.CreateBin(Bin{Name: "Bin Two", AccessGroupID: 20, ManagerUserIDs: []int{3}})
	if err != nil {
		t.Fatalf("CreateBin b2: %v", err)
	}
	if b1.Revision != 1 || b2.Revision != 1 {
		t.Fatalf("expected initial Revision=1, got b1=%d b2=%d", b1.Revision, b2.Revision)
	}

	// Rebinding AccessGroupID keeps FindBinByGroup secondary index exact.
	b1Upd, err := st.UpdateBin(b1.ID, func(p *Bin) error {
		p.AccessGroupID = 15
		return nil
	})
	if err != nil {
		t.Fatalf("UpdateBin rebind: %v", err)
	}
	if b1Upd.Revision != 2 {
		t.Fatalf("expected Revision=2 after UpdateBin, got %d", b1Upd.Revision)
	}
	if _, ok := st.FindBinByGroup(10, 0); ok {
		t.Fatalf("expected old AccessGroupID 10 removed from index")
	}
	if found, ok := st.FindBinByGroup(15, 0); !ok || found.ID != b1.ID {
		t.Fatalf("expected new AccessGroupID 15 indexed to b1, got %+v ok=%v", found, ok)
	}

	// TimeRule CRUD bumps Bin.Revision monotonically and maintains timeRuleByID index.
	tr, err := st.CreateTimeRule(TimeRule{BinID: b1.ID, Name: "Limit", Enabled: true})
	if err != nil {
		t.Fatalf("CreateTimeRule: %v", err)
	}
	gotB1, _ := st.GetBin(b1.ID)
	if gotB1.Revision <= b1Upd.Revision {
		t.Fatalf("expected Revision incremented on CreateTimeRule, got %d <= %d", gotB1.Revision, b1Upd.Revision)
	}
	if gotTR, err := st.GetTimeRule(b1.ID, tr.ID); err != nil || gotTR.Name != "Limit" {
		t.Fatalf("GetTimeRule index lookup failed: %+v err=%v", gotTR, err)
	}

	// Atomic DeleteCollectionAtomicWithCleanups persists tombstones and removes collection together.
	col, err := st.CreateCollection(SharedCollection{BinID: b1.ID, Title: "Weekend"})
	if err != nil {
		t.Fatalf("CreateCollection: %v", err)
	}
	if err := st.DeleteCollectionAtomicWithCleanups(b1.ID, col.ID, []PendingMirrorCleanup{
		{
			BinID:              b1.ID,
			OriginalGroupID:    15,
			CollectionID:       col.ID,
			UserID:             4,
			ProfileID:          "p-4",
			RemoteCollectionID: "remote-col-4",
			Reason:             "collection_deleted",
			LastError:          "500 error",
		},
	}); err != nil {
		t.Fatalf("DeleteCollectionAtomicWithCleanups: %v", err)
	}
	if _, err := st.GetCollection(b1.ID, col.ID); !errors.Is(err, ErrCollectionNotFound) {
		t.Fatalf("expected collection deleted from index, got err=%v", err)
	}
	if pending := st.ListPendingMirrorCleanups(b1.ID); len(pending) != 1 || pending[0].RemoteCollectionID != "remote-col-4" {
		t.Fatalf("expected 1 durable PendingMirrorCleanup, got %+v", pending)
	}

	// Concurrent reads and independent-Bin writes must be race-free.
	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		go func(iter int) {
			defer wg.Done()
			for j := 0; j < 10; j++ {
				if iter%2 == 0 {
					_, _ = st.UpdateBin(b1.ID, func(p *Bin) error {
						p.Description = fmt.Sprintf("b1-%d-%d", iter, j)
						return nil
					})
				} else {
					_, _ = st.UpdateBin(b2.ID, func(p *Bin) error {
						p.Description = fmt.Sprintf("b2-%d-%d", iter, j)
						return nil
					})
				}
				_, _ = st.GetBin(b1.ID)
				_, _ = st.GetBin(b2.ID)
				_, _ = st.FindBinByGroup(20, 0)
			}
		}(i)
	}
	wg.Wait()
}
