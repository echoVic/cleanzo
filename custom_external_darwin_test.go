package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestDarwinExternalCustomFoldersAndModels verifies external custom junk folders and custom AI model folders on macOS.
func TestDarwinExternalCustomFoldersAndModels(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "home")
	volRoot := filepath.Join(root, "Volumes")
	sharedRoot := filepath.Join(root, "Shared")
	realDisk := filepath.Join(root, "RealDisk")
	for _, dir := range []string{home, volRoot, sharedRoot, realDisk} {
		mustMkdir(t, dir)
	}
	setHome(t, home)
	tmp := filepath.Join(home, "tmp")
	mustMkdir(t, tmp)
	t.Setenv("TMPDIR", "/Applications")
	if allowedTemp(homeDir(), os.TempDir()) {
		t.Fatal("expected isolated TMPDIR to be outside allowedTemp")
	}

	savedVol, savedShared, savedStatfs := darwinVolumesRoot, darwinSharedRoot, darwinStatfs
	t.Cleanup(func() {
		darwinVolumesRoot, darwinSharedRoot, darwinStatfs = savedVol, savedShared, savedStatfs
	})
	darwinVolumesRoot = volRoot
	darwinSharedRoot = sharedRoot

	// Force local + writable flags so tests don't depend on host mount flags of temp dir.
	writableLocal := func(path string, st *syscall.Statfs_t) error {
		st.Flags = darwinMntLocal
		return nil
	}
	darwinStatfs = writableLocal

	// 1. Custom junk folders: /Volumes/<disk>/Workbuddy and /Users/Shared/Workbuddy.
	volWorkbuddy := filepath.Join(volRoot, "ExternalSSD", "Workbuddy")
	sharedWorkbuddy := filepath.Join(sharedRoot, "Workbuddy")
	volFile := filepath.Join(volWorkbuddy, "tasks", "task1.log")
	sharedFile := filepath.Join(sharedWorkbuddy, "cache.bin")
	writeFile(t, volFile, 256)
	writeFile(t, sharedFile, 512)

	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{
			{Name: "Workbuddy SSD", Path: volWorkbuddy, Enabled: true},
			{Name: "Workbuddy Shared", Path: sharedWorkbuddy, Enabled: true},
		},
	}); err != nil {
		t.Fatalf("SaveSettings external custom folders: %v", err)
	}

	// Built-in safeToClean, CleanPaths, and TrashPath must remain strictly scoped to home/temp.
	for _, p := range []string{volWorkbuddy, volFile, sharedWorkbuddy, sharedFile} {
		if safeToClean(p) {
			t.Fatalf("safeToClean must still reject external path %q", p)
		}
		if res := (Cleaner{}).CleanPaths([]string{p}); res.Moved != 0 || len(res.Failed) == 0 {
			t.Fatalf("CleanPaths must still reject external path %q: %+v", p, res)
		}
		if _, err := (Cleaner{}).TrashPath(p); err == nil {
			t.Fatalf("TrashPath must still reject external path %q", p)
		}
	}

	env := junkEnv{home: home, tmp: tmp, rules: darwinJunkRules, apps: buildAppIndex(nil), guard: &usageGuard{running: map[string]bool{}}, fda: true, findTool: func(string) string { return "" }}
	env.settings = (Cleaner{}).GetSettings()
	items, _ := scanJunk(context.Background(), env, nil, nil)
	ids := map[string]JunkItem{}
	for _, it := range items {
		ids[it.ID] = it
	}
	if it, ok := ids["custom:"+volWorkbuddy]; !ok || it.Size != 256 {
		t.Fatalf("volume custom item = %+v, ok=%v", it, ok)
	}
	if it, ok := ids["custom:"+sharedWorkbuddy]; !ok || it.Size != 512 {
		t.Fatalf("shared custom item = %+v, ok=%v", it, ok)
	}

	res := cleanJunk(context.Background(), env, []JunkSelection{
		{ID: "custom:" + volWorkbuddy},
		{ID: "custom:" + sharedWorkbuddy},
	}, time.Time{}, cleanHooks{})
	if len(res) != 2 || res[0].Trashed != 256 || res[1].Trashed != 512 {
		t.Fatalf("clean external custom = %+v", res)
	}
	if exists(volFile) || exists(sharedFile) {
		t.Fatal("cleaned external custom entries still exist")
	}
	if !exists(volWorkbuddy) || !exists(sharedWorkbuddy) {
		t.Fatal("custom root folders themselves should stay")
	}

	// 2. Custom AI model folder on /Volumes/ExternalSSD/Models.
	var trashed []string
	savedTrash := trashItem
	t.Cleanup(func() { trashItem = savedTrash })
	trashItem = func(p string) error {
		trashed = append(trashed, p)
		return os.RemoveAll(p)
	}

	modelsDir := filepath.Join(volRoot, "ExternalSSD", "Models")
	weight := filepath.Join(modelsDir, "deepseek.gguf")
	bundle := filepath.Join(modelsDir, "qwen-mlx")
	writeFile(t, weight, 4096)
	writeFile(t, filepath.Join(bundle, "config.json"), 16)
	writeFile(t, filepath.Join(bundle, "model.safetensors"), 8192)
	escapeLink := filepath.Join(modelsDir, "escape.gguf")
	if err := os.Symlink(filepath.Join(home, "elsewhere.gguf"), escapeLink); err != nil {
		t.Fatal(err)
	}

	if err := (Cleaner{}).SaveSettings(Settings{
		ModelFolders: []CustomFolder{
			{Name: "External Models", Path: modelsDir, Enabled: true},
		},
	}); err != nil {
		t.Fatalf("SaveSettings external model folder: %v", err)
	}

	sources := (Cleaner{}).ListAIModelSources()
	foundSource := false
	for _, s := range sources {
		if s.ID == "custom:"+modelsDir && s.Name == "External Models" && s.Installed {
			foundSource = true
		}
	}
	if !foundSource {
		t.Fatalf("external custom model source missing from %+v", sources)
	}

	scan, err := (Cleaner{}).ScanAIModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	customModels := aiModelSourceOf(t, scan, "custom:"+modelsDir)
	if len(customModels.Models) != 2 {
		t.Fatalf("external custom models = %+v", customModels)
	}
	_ = aiModelNamed(t, customModels, "deepseek.gguf")
	_ = aiModelNamed(t, customModels, "qwen-mlx")

	aiRes, err := (Cleaner{}).CleanAIModels(context.Background(), []AIModelSelection{
		{Source: customModels.ID, Models: []string{weight, bundle, escapeLink}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(aiRes.Parts) != 3 || aiRes.Parts[0].Moved != 1 || aiRes.Parts[1].Moved != 1 || aiRes.Parts[2].Skipped != "changed" || len(trashed) != 2 {
		t.Fatalf("external model clean = %+v, trashed = %v", aiRes.Parts, trashed)
	}
	if exists(weight) || exists(bundle) {
		t.Fatal("cleaned external models still exist")
	}

	// 3. Reject protected/unsafe external paths.
	mustMkdir(t, filepath.Join(volRoot, "ExternalSSD", "Photos Library.photoslibrary"))
	mustMkdir(t, filepath.Join(volRoot, "ExternalSSD", "System", "Library"))
	mustMkdir(t, filepath.Join(volRoot, "ExternalSSD", "Users", "alice"))
	mustMkdir(t, filepath.Join(volRoot, "ExternalSSD", "Backups.backupdb", "mac"))
	mustMkdir(t, filepath.Join(volRoot, "ExternalSSD", ".Trashes"))
	mustMkdir(t, filepath.Join(sharedRoot, "Relocated Items", "Security"))

	rejected := []string{
		"/",
		"/Applications/Workbuddy",
		"/System",
		"/Library",
		"/Users/other/Workbuddy",
		"/opt/Workbuddy",
		volRoot,
		filepath.Join(volRoot, "ExternalSSD"),
		filepath.Join(volRoot, "ExternalSSD", ".Trashes"),
		filepath.Join(volRoot, "ExternalSSD", "Backups.backupdb", "mac"),
		filepath.Join(volRoot, "ExternalSSD", "System", "Library"),
		filepath.Join(volRoot, "ExternalSSD", "Users", "alice"),
		filepath.Join(volRoot, "ExternalSSD", "Photos Library.photoslibrary"),
		sharedRoot,
		filepath.Join(sharedRoot, "Relocated Items", "Security"),
	}
	for _, p := range rejected {
		err := (Cleaner{}).SaveSettings(Settings{
			Custom: []CustomFolder{{Name: "bad", Path: p, Enabled: true}},
		})
		var ce codeError
		if !errors.As(err, &ce) || ce.Code != "folder-protected" {
			t.Errorf("SaveSettings(%q) = %v, want folder-protected", p, err)
		}
		if err := (Cleaner{}).SaveSettings(Settings{
			ModelFolders: []CustomFolder{{Name: "bad", Path: p, Enabled: true}},
		}); !errors.As(err, &ce) || ce.Code != "folder-protected" {
			t.Errorf("SaveSettings ModelFolders(%q) = %v, want folder-protected", p, err)
		}
	}

	// Read-only volume and network volume must be rejected.
	darwinStatfs = func(path string, st *syscall.Statfs_t) error {
		st.Flags = darwinMntLocal | darwinMntRdonly
		return nil
	}
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "ro", Path: volWorkbuddy, Enabled: true}},
	}); err == nil {
		t.Fatal("read-only volume accepted")
	}
	darwinStatfs = func(path string, st *syscall.Statfs_t) error {
		st.Flags = 0
		return nil
	}
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "net", Path: volWorkbuddy, Enabled: true}},
	}); err == nil {
		t.Fatal("network volume accepted")
	}
	darwinStatfs = writableLocal

	// Symlinked volume root and symlinked subdir must be rejected.
	mustMkdir(t, filepath.Join(realDisk, "Workbuddy"))
	symVol := filepath.Join(volRoot, "LinkedDisk")
	if err := os.Symlink(realDisk, symVol); err != nil {
		t.Fatal(err)
	}
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "symvol", Path: filepath.Join(symVol, "Workbuddy"), Enabled: true}},
	}); err == nil {
		t.Fatal("symlinked volume root accepted")
	}

	symSub := filepath.Join(volRoot, "ExternalSSD", "LinkedSub")
	if err := os.Symlink(realDisk, symSub); err != nil {
		t.Fatal(err)
	}
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "symsub", Path: symSub, Enabled: true}},
	}); err == nil {
		t.Fatal("symlinked subdir accepted")
	}

	// Unplugged volume re-validation: when volume disappears (or turns into symlink),
	// scan/clean yields nothing and never touches anything outside.
	unpluggedVol := filepath.Join(volRoot, "TempSSD")
	unpluggedDir := filepath.Join(unpluggedVol, "Workbuddy")
	mustMkdir(t, unpluggedDir)
	writeFile(t, filepath.Join(unpluggedDir, "a.tmp"), 128)
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "unplugged", Path: unpluggedDir, Enabled: true}},
	}); err != nil {
		t.Fatalf("SaveSettings mounted TempSSD: %v", err)
	}
	if err := os.RemoveAll(unpluggedVol); err != nil {
		t.Fatal(err)
	}
	env.settings = (Cleaner{}).GetSettings()
	items, _ = scanJunk(context.Background(), env, nil, nil)
	for _, it := range items {
		if it.ID == "custom:"+unpluggedDir && it.Size > 0 {
			t.Fatalf("unplugged volume still reported non-zero size: %+v", it)
		}
	}
	// If the mount point name is later replaced by a symlink to home data, re-validation blocks it.
	secret := filepath.Join(home, "Documents", "secret.txt")
	writeFile(t, secret, 64)
	if err := os.Symlink(filepath.Join(home, "Documents"), unpluggedVol); err != nil {
		t.Fatal(err)
	}
	if safeCustomPath(unpluggedDir) {
		t.Fatal("re-validation accepted symlinked mount point")
	}
	cleanJunk(context.Background(), env, []JunkSelection{{ID: "custom:" + unpluggedDir}}, time.Time{}, cleanHooks{})
	if !exists(secret) {
		t.Fatal("re-validation allowed cleanup through replaced mount symlink")
	}

	// In-home custom path still respects protected dirs.
	dl := filepath.Join(home, "Downloads")
	mustMkdir(t, dl)
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "dl", Path: dl, Enabled: true}},
	}); err == nil {
		t.Fatal("protected ~/Downloads was accepted")
	}
}
