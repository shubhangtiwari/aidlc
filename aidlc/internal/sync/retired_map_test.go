package sync_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shubhangtiwari/aidlc/aidlc/internal/contract"
	"github.com/shubhangtiwari/aidlc/aidlc/internal/source"
	templatesync "github.com/shubhangtiwari/aidlc/aidlc/internal/sync"
	"github.com/shubhangtiwari/aidlc/aidlc/internal/testutil"
)

func TestRetiredMapCleanupRechecksFilesBeforeRemoval(t *testing.T) {
	target := t.TempDir()
	const ignore = "docs/map/.gitignore"
	const installed = "repo-map.sqlite\n"
	const edited = "# keep my notes\n"
	testutil.WriteFile(t, target, ignore, installed)
	plan := templatesync.Plan{Files: map[string]source.File{
		".ai/Makefile.inc": {Content: []byte("ai-doctor:\n")},
	}}
	decisions, err := templatesync.PlanRetiredMapCleanup(target, &contract.TargetManifest{}, plan)
	if err != nil || len(decisions) != 1 || !decisions[0].RemovesFile() {
		t.Fatalf("cleanup plan = %+v, %v", decisions, err)
	}
	testutil.WriteFile(t, target, ignore, edited)
	decisions, removed, err := templatesync.ApplyRetiredMapCleanup(target, decisions)
	if err != nil || len(removed) != 0 || decisions[0].RemovesFile() {
		t.Fatalf("cleanup after edit = %+v, %v, %v", decisions, removed, err)
	}
	if got := testutil.ReadFile(t, target, ignore); got != edited {
		t.Fatalf("edited file = %q", got)
	}
}

func TestRetiredMapCleanupPreservesSymlinkedDirectory(t *testing.T) {
	target, outside := t.TempDir(), t.TempDir()
	const installed = "repo-map.sqlite\n"
	testutil.WriteFile(t, outside, ".gitignore", installed)
	if err := os.Mkdir(filepath.Join(target, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, "docs", "map")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	plan := templatesync.Plan{Files: map[string]source.File{
		".ai/Makefile.inc": {Content: []byte("ai-doctor:\n")},
	}}
	decisions, err := templatesync.PlanRetiredMapCleanup(target, &contract.TargetManifest{}, plan)
	if err != nil || len(decisions) != 1 || decisions[0].Path != "docs/map" || decisions[0].RemovesFile() {
		t.Fatalf("cleanup plan = %+v, %v", decisions, err)
	}
	if got := testutil.ReadFile(t, outside, ".gitignore"); got != installed {
		t.Fatalf("external file = %q", got)
	}
}
