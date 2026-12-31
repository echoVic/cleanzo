package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestWindowsExternalCustomFoldersAndModels verifies external custom junk folders and model folders on Windows.
func TestWindowsExternalCustomFoldersAndModels(t *testing.T) {
	env := testEnv(t)
	env.windowsLayout = true
	env.rules = windowsJunkRules
	noOpenFiles(t)

	savedWinRoot := statusWindowsRoot
	statusWindowsRoot = `Z:\Windows`
	t.Cleanup(func() { statusWindowsRoot = savedWinRoot })

	outside := t.TempDir()
	workbuddy := filepath.Join(outside, "Workbuddy")
	taskFile := filepath.Join(workbuddy, "tasks", "task1.log")
	writeFile(t, taskFile, 320)

	// 1. SaveSettings + ScanJunk + CleanJunk (exercising real recycleCustomWithContext with mocked shell).
	if err := (Cleaner{}).SaveSettings(Settings{
		Custom: []CustomFolder{{Name: "Workbuddy", Path: workbuddy, Enabled: true}},
	}); err != nil {
		t.Fatalf("SaveSettings external Windows folder: %v", err)
	}

	// Built-in safeToClean and recycle must continue rejecting paths outside profile.
	if safeToClean(workbuddy) || safeToClean(taskFile) {
		t.Fatal("safeToClean accepted external Windows folder")
	}
	if err := recycle(taskFile); !errors.Is(err, errBlocked) {
		t.Fatalf("recycle(external) = %v, want errBlocked", err)
	}

	env.settings = (Cleaner{}).GetSettings()
	items, _ := scanJunk(context.Background(), env, nil, nil)
	found := false
	for _, it := range items {
		if it.ID == "custom:"+workbuddy {
			found = true
			if it.Size != 320 {
				t.Fatalf("scanned custom size = %d, want 320", it.Size)
			}
		}
	}
	if !found {
		t.Fatalf("custom external folder missing from scan: %+v", items)
	}

	savedTrashCustom, savedDrive, savedShell, savedSettings, savedOwner := trashCustomWithContext, getDriveType, shellRecycle, recycleSettings, recycleOwner
	t.Cleanup(func() {
		trashCustomWithContext, getDriveType, shellRecycle, recycleSettings, recycleOwner = savedTrashCustom, savedDrive, savedShell, savedSettings, savedOwner
	})
	trashCustomWithContext = recycleCustomWithContext
	recycleSettings = func(*uint16) (uint32, uint32, bool) { return 0, 0, false }
	recycleOwner = func() uintptr { return 0 }
	getDriveType = func(*uint16) uint32 { return windows.DRIVE_FIXED }
	recycled := []string{}
	shellRecycle = func(op *shellFileOperation) int32 {
		p := windows.UTF16PtrToString(op.from)
		recycled = append(recycled, p)
		_ = os.RemoveAll(p)
		return 0
	}

	res := cleanJunk(context.Background(), env, []JunkSelection{{ID: "custom:" + workbuddy}}, time.Time{}, cleanHooks{})
	if len(res) != 1 || res[0].Trashed != 320 || len(recycled) != 1 {
		t.Fatalf("clean external custom = %+v, recycled = %v", res, recycled)
	}
	if exists(taskFile) || !exists(workbuddy) {
		t.Fatal("cleaned task subdir should be removed while custom root stays")
	}

	// 2. Non-fixed drives must be refused by both SaveSettings and recycleCustomWithContext.
	for _, kind := range []uint32{windows.DRIVE_REMOVABLE, windows.DRIVE_REMOTE} {
		getDriveType = func(*uint16) uint32 { return kind }
		if err := (Cleaner{}).SaveSettings(Settings{
			Custom: []CustomFolder{{Name: "ext", Path: workbuddy, Enabled: true}},
		}); err == nil {
			t.Fatalf("non-fixed drive kind %d accepted in SaveSettings", kind)
		}
		keep := filepath.Join(workbuddy, "keep.bin")
		writeFile(t, keep, 64)
		if err := recycleCustomWithContext(context.Background(), keep); !errors.Is(err, errBlocked) || !exists(keep) {
			t.Fatalf("non-fixed drive kind %d allowed in recycleCustomWithContext: %v", kind, err)
		}
	}
	getDriveType = func(*uint16) uint32 { return windows.DRIVE_FIXED }

	// 3. Nested junction and offline attribute inside external custom folder must be refused.
	target := t.TempDir()
	writeFile(t, filepath.Join(target, "secret.txt"), 64)
	junction := filepath.Join(workbuddy, "escape")
	makeJunction(t, junction, target)
	if safeCustomPath(filepath.Join(junction, "secret.txt")) || platformCustomRemovalSafe(workbuddy) {
		t.Fatal("external custom folder allowed nested junction")
	}
	if err := os.Remove(junction); err != nil {
		t.Fatal(err)
	}

	offline := filepath.Join(workbuddy, "offline.bin")
	writeFile(t, offline, 64)
	p := windows.StringToUTF16Ptr(offline)
	if err := windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_OFFLINE); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = windows.SetFileAttributes(p, windows.FILE_ATTRIBUTE_NORMAL) })
	if platformCustomRemovalSafe(workbuddy) {
		t.Fatal("external custom folder allowed offline file")
	}
	if err := recycleCustomWithContext(context.Background(), offline); !errors.Is(err, errBlocked) {
		t.Fatalf("recycleCustomWithContext(offline) = %v, want errBlocked", err)
	}

	// 4. Custom AI model folder outside profile: SaveSettings + ScanAIModels + CleanAIModels.
	modelsDir := filepath.Join(outside, "Models")
	weight := filepath.Join(modelsDir, "llama.gguf")
	bundle := filepath.Join(modelsDir, "qwen-bundle")
	writeFile(t, weight, 2048)
	writeFile(t, filepath.Join(bundle, "config.json"), 16)
	writeFile(t, filepath.Join(bundle, "weights.safetensors"), 4096)

	if err := (Cleaner{}).SaveSettings(Settings{
		ModelFolders: []CustomFolder{{Name: "D Models", Path: modelsDir, Enabled: true}},
	}); err != nil {
		t.Fatalf("SaveSettings external model folder: %v", err)
	}
	scan, err := (Cleaner{}).ScanAIModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	custom := aiModelSourceOf(t, scan, "custom:"+modelsDir)
	if len(custom.Models) != 2 {
		t.Fatalf("external custom models = %+v", custom)
	}
	_ = aiModelNamed(t, custom, "llama.gguf")
	_ = aiModelNamed(t, custom, "qwen-bundle")

	aiRes, err := (Cleaner{}).CleanAIModels(context.Background(), []AIModelSelection{
		{Source: custom.ID, Models: []string{weight, bundle}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(aiRes.Parts) != 2 || aiRes.Parts[0].Moved != 1 || aiRes.Parts[1].Moved != 1 {
		t.Fatalf("external model clean = %+v", aiRes.Parts)
	}
	if exists(weight) || exists(bundle) {
		t.Fatal("cleaned external models still exist")
	}

	// 5. Real statusWindowsRoot rejects system, public users, drive roots, recycle bin, and OneDrive.
	statusWindowsRoot = savedWinRoot
	for _, bad := range []string{`C:\Windows\Temp`, `C:\Users\Public\Work`, `D:\`, `D:\$Recycle.Bin`, `D:\OneDrive\Work`} {
		if err := (Cleaner{}).SaveSettings(Settings{
			Custom: []CustomFolder{{Name: "bad", Path: bad, Enabled: true}},
		}); err == nil {
			t.Errorf("SaveSettings accepted blocked path %q", bad)
		}
	}
}
