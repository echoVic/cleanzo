package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// windowsFileInfo supplies Windows attributes without altering a real fixture.
type windowsFileInfo struct {
	fs.FileInfo
	attributes syscall.Win32FileAttributeData
}

// Sys returns the attributes being exercised by a test.
func (info windowsFileInfo) Sys() any { return &info.attributes }

// TestWindowsFileMetadata blocks every placeholder flag and uses creation age.
func TestWindowsFileMetadata(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file")
	writeFile(t, path, 123)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	mod := info.ModTime()
	for _, tc := range []struct{ created, written, want time.Time }{
		{mod.Add(-time.Hour), mod, mod},
		{mod.Add(time.Hour), mod, mod.Add(time.Hour)},
		{mod, mod.Add(2 * time.Hour), mod.Add(2 * time.Hour)},
	} {
		data := windowsFileInfo{FileInfo: info, attributes: syscall.Win32FileAttributeData{
			CreationTime: syscall.NsecToFiletime(tc.created.UnixNano()), LastWriteTime: syscall.NsecToFiletime(tc.written.UnixNano()),
		}}
		if got := changedAt(data); !got.Equal(tc.want) {
			t.Errorf("changedAt=%v, want %v", got, tc.want)
		}
	}
	for _, flag := range []uint32{windows.FILE_ATTRIBUTE_REPARSE_POINT, windows.FILE_ATTRIBUTE_OFFLINE, windows.FILE_ATTRIBUTE_RECALL_ON_OPEN, windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS} {
		data := windowsFileInfo{FileInfo: info, attributes: syscall.Win32FileAttributeData{FileAttributes: flag}}
		if !removalRefused(path, data) {
			t.Errorf("attribute %#x was allowed", flag)
		}
	}
	if removalRefused(path, info) || onDisk(info) != 123 {
		t.Fatal("ordinary file metadata was not read")
	}
	if mountPoint(filepath.Dir(path)) {
		t.Fatal("ordinary sandbox directory was treated as another volume")
	}
}

// TestWindowsStubsCleanNothing keeps real entry points closed when the snapshot fails.
func TestWindowsStubsCleanNothing(t *testing.T) {
	env := testEnv(t)
	path := filepath.Join(env.home, "cleanup", "keep.bin")
	writeFile(t, path, 123)
	saved := snapshotProcesses
	snapshotProcesses = func() ([]procInfo, error) { return nil, errors.New("snapshot failed") }
	t.Cleanup(func() { snapshotProcesses = saved })
	if _, _, err := runningApps(); err == nil {
		t.Fatal("runningApps did not fail closed")
	}
	if _, err := psCommands(); err == nil || !toolBusy(nil) {
		t.Fatal("toolBusy did not fail closed")
	}
	if _, err := (Cleaner{}).TrashPath(path); !errors.Is(err, errUsageUnknown) {
		t.Fatalf("TrashPath error=%v", err)
	}
	result := (Cleaner{}).CleanPaths([]string{path})
	if result.Moved != 0 || len(result.Failed) == 0 || !exists(path) {
		t.Fatalf("CleanPaths did not preserve the file: %+v", result)
	}
	env.guard = probeUsage()
	env.settings.Custom = []CustomFolder{{Name: "cleanup", Path: filepath.Dir(path), Enabled: true}}
	results := cleanJunk(context.Background(), env, []JunkSelection{{ID: "custom:" + filepath.Dir(path)}}, time.Time{}, cleanHooks{})
	if len(results) != 1 || results[0].Freed != 0 || results[0].Trashed != 0 || !exists(path) {
		t.Fatalf("CleanJunk did not preserve the file: %+v", results)
	}
	source := realStatusSource()
	busy, total := source.cpu()
	if total == 0 || busy > total || source.memory().Total == 0 || source.disk().Total <= 0 || len(source.procs()) == 0 || workspaceTerminate(int32(os.Getpid())) {
		t.Fatal("live status readings unavailable or self termination accepted")
	}

}

// TestWindowsHomeEnvironment checks the test sandbox and per-test directory overrides.
func TestWindowsHomeEnvironment(t *testing.T) {
	sandbox := homeDir()
	if !within(os.TempDir(), sandbox) {
		t.Fatal("test temp directory escaped the sandbox profile")
	}
	home := t.TempDir()
	setHome(t, home)
	if homeDir() != home || os.Getenv("USERPROFILE") != home || configPath() != filepath.Join(home, "AppData", "Roaming", "Cleanzo", "config.json") || skillUpdatesPath() != filepath.Join(home, "AppData", "Roaming", "Cleanzo", "skill-updates.json") {
		t.Fatal("per-test home or config directory escaped the fixture")
	}
	for _, key := range []string{"APPDATA", "LOCALAPPDATA"} {
		if info, err := os.Stat(os.Getenv(key)); err != nil || !info.IsDir() || !within(os.Getenv(key), home) {
			t.Fatalf("%s does not name a fixture directory", key)
		}
	}
	if expandHome(`~\cache\file`) != filepath.Join(home, "cache", "file") || !within(strings.ToUpper(filepath.Join(home, "cache")), strings.ToLower(home)) {
		t.Fatal("Windows home expansion or case-insensitive containment failed")
	}
}

// TestPlatformImportSourceReadsOutsideTheProfile pins the read-only source rule:
// a skill may be imported from any local folder, while removals stay inside the
// profile and reparse points are refused on the way.
func TestPlatformImportSourceReadsOutsideTheProfile(t *testing.T) {
	home := t.TempDir()
	setHome(t, home)
	outside := t.TempDir()
	if !platformImportSource(outside) {
		t.Fatalf("read-only source outside the profile refused: %q", outside)
	}
	if platformCleanPath(outside) {
		t.Fatal("cleaning accepted a path outside the profile")
	}
	skill := filepath.Join(outside, "demo")
	mustMkdir(t, skill)
	writeFile(t, filepath.Join(skill, "SKILL.md"), 12)
	if !platformImportSource(skill) {
		t.Fatalf("skill folder outside the profile refused: %q", skill)
	}
	for _, bad := range []string{`\\server\share\skill`, `\\?\C:\skill`, `C:\.`, `relative\folder`} {
		if platformImportSource(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	link := filepath.Join(outside, "linked")
	if err := os.Symlink(outside, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if platformImportSource(link) {
		t.Errorf("accepted a reparse point: %q", link)
	}
}
