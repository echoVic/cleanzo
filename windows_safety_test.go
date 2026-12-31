package main

import (
	"reflect"
	"testing"
)

// TestWindowsLocalPaths rejects device namespaces, streams and nonlocal paths before normalization.
func TestWindowsLocalPaths(t *testing.T) {
	for _, p := range []string{`\\server\share\x`, `\\?\C:\home\x`, `\\.\C:\home\x`, `C:\home\x:stream`, `C:relative`, `\relative`, `//server/share`, `C:\home\x\..\y:stream`, "C:\\x\x00bad", `C:\x*`, `C:\x?`} {
		if windowsLocalPath(p) {
			t.Errorf("accepted %q", p)
		}
	}
	for _, p := range []string{`C:\Users\A\cache`, `d:/Profile/cache`} {
		if !windowsLocalPath(p) {
			t.Errorf("refused %q", p)
		}
	}
}

// TestWindowsArgumentPaths extracts decoded absolute tokens and flag values, including unsupported usage namespaces.
func TestWindowsArgumentPaths(t *testing.T) {
	args := []string{`C:\Program Files\Fake\fake.exe`, `--user-data-dir=C:\Users\A\User Data`, `--cache`, `C:\Users\A\cache`, `--x=relative`, `https://example.com:80`, `--extended=\\?\C:\Users\A\Data`, `\\server\share`}
	want := []string{`C:\Program Files\Fake\fake.exe`, `C:\Users\A\User Data`, `C:\Users\A\cache`, `\\?\C:\Users\A\Data`, `\\server\share`}
	if got := windowsArgumentPaths(args); !reflect.DeepEqual(got, want) {
		t.Errorf("paths=%q want %q", got, want)
	}
}

// TestWindowsUsagePathNormalization accepts local namespaces without changing deletion-input restrictions.
func TestWindowsUsagePathNormalization(t *testing.T) {
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`, ``} {
		want := `C:\Users\A\cache`
		if got := windowsUsagePath(prefix + want); got != want {
			t.Errorf("usage path=%q want %q", got, want)
		}
	}
	for _, path := range []string{`\\server\share\data`, `\\.\pipe\docker_engine`, `relative`} {
		if got := windowsUsagePath(path); got != "" {
			t.Errorf("non-local usage path=%q", got)
		}
	}
}

// TestWindowsExternalSafe verifies external custom folder allow/block rules on every host.
func TestWindowsExternalSafe(t *testing.T) {
	home := `C:\Users\Alice`
	winRoot := `C:\Windows`
	envDirs := []string{
		`C:\Users\Alice\AppData\Roaming`,
		`C:\Users\Alice\AppData\Local`,
		`D:\Redirected\AppData`,
	}
	envTrees := []string{
		`C:\Users\Alice\OneDrive`,
		`D:\Cloud\OneDrive`,
		`D:\Redirected\AppData\Cleanzo`,
		`C:\Program Files`,
		`C:\Program Files (x86)`,
		`C:\ProgramData`,
		`D:\CleanzoConfig`,
	}

	allowed := []string{
		`D:\Workbuddy`,
		`D:\Workbuddy\tasks`,
		`D:\AI\Models`,
		`C:\Workbuddy`,
		`E:\Cache\Sub`,
	}
	for _, p := range allowed {
		if !windowsExternalSafe(p, home, winRoot, envDirs, envTrees) {
			t.Errorf("expected allowed external path: %q", p)
		}
	}

	blocked := []string{
		`C:\`,
		`D:\`,
		`E:\`,
		`C:\Windows`,
		`C:\Windows\Temp`,
		`D:\Windows`,
		`D:\Windows\System32`,
		`C:\Program Files\App`,
		`D:\Program Files\App`,
		`D:\Program Files (x86)\App`,
		`D:\ProgramData\Vendor`,
		`C:\Users`,
		`C:\Users\Public`,
		`C:\Users\Bob\Workbuddy`,
		`C:\Users\Alice\Workbuddy`,
		`C:\Users\Alice\Documents\Workbuddy`,
		`D:\$Recycle.Bin`,
		`D:\$Recycle.Bin\S-1-5-21`,
		`D:\System Volume Information\x`,
		`D:\Recovery\OEM`,
		`D:\Boot\BCD`,
		`D:\EFI\Microsoft`,
		`D:\WindowsApps\pkg`,
		`D:\WpSystem\S-1-5-21`,
		`D:\Windows.old\Users`,
		`D:\$WINDOWS.~BT\Sources`,
		`D:\OneDrive\Work`,
		`D:\OneDrive - Work\Docs`,
		`D:\Cloud\OneDrive\Docs`,
		`D:\Cloud`,
		`D:\Redirected\AppData`,
		`D:\Redirected\AppData\Cleanzo\cache`,
		`D:\CleanzoConfig\settings`,
		`D:\Media\Photos Library.photoslibrary`,
		`D:\Media\My.photoslibrary\originals`,
		`\\server\share\Workbuddy`,
		`\\?\D:\Workbuddy`,
		`D:\Workbuddy:stream`,
	}
	for _, p := range blocked {
		if windowsExternalSafe(p, home, winRoot, envDirs, envTrees) {
			t.Errorf("expected blocked external path: %q", p)
		}
	}

	// Custom profile on D:\Users\Alice blocks D:\Users and sibling users too.
	dHome := `D:\Users\Alice`
	for _, p := range []string{`D:\Users`, `D:\Users\Bob\Workbuddy`, `D:\Users\Alice\Cache`} {
		if windowsExternalSafe(p, dHome, winRoot, envDirs, envTrees) {
			t.Errorf("expected blocked custom-profile users path: %q", p)
		}
	}
	if !windowsExternalSafe(`D:\Workbuddy`, dHome, winRoot, envDirs, envTrees) {
		t.Fatal("expected D:\\Workbuddy allowed when profile is on D:\\Users\\Alice")
	}

	// Fail closed when Windows directory is empty or invalid.
	if windowsExternalSafe(`D:\Workbuddy`, home, "", envDirs, envTrees) {
		t.Fatal("expected fail-closed when winRoot is empty")
	}
}
