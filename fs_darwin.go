package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// changedAt is when a file last changed: its modification time, or its
// status change time, which moving, copying and extracting set, while they
// keep the modification time of the original.
func changedAt(info fs.FileInfo) time.Time {
	t := info.ModTime()
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		if c := time.Unix(st.Ctimespec.Unix()); c.After(t) {
			return c
		}
	}
	return t
}

// onDisk is a file's length, or the space its blocks take when that is less.
func onDisk(info fs.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return min(info.Size(), st.Blocks*512)
	}
	return info.Size()
}

// hardLinkID names a file with more than one hard link, so it is counted once.
func hardLinkID(info fs.FileInfo) (uint64, bool) {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
		return st.Ino, true
	}
	return 0, false
}

// deviceOf names the volume an entry lives on, to keep walks on one volume.
func deviceOf(info fs.FileInfo) uint64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// protectedFlags are the file flags under which macOS refuses to remove an
// entry: immutable, append-only, and the restricted and no-unlink flags of
// System Integrity Protection.
const protectedFlags = 0x2 | 0x4 | 0x20000 | 0x40000 | 0x80000 | 0x100000

// removalRefused reports whether macOS would refuse to remove the entry:
// its flags forbid it, or, for a folder, privacy protection forbids reading
// it (EPERM, unlike the EACCES of mere permissions, which removeAll fixes).
func removalRefused(path string, info fs.FileInfo) bool {
	if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Flags&protectedFlags != 0 {
		return true
	}
	if info.IsDir() {
		f, err := os.Open(path)
		if err != nil {
			return errors.Is(err, syscall.EPERM)
		}
		f.Close()
	}
	return false
}

// diskStat returns the capacity of the boot volume.
func diskStat() DiskStat {
	var st syscall.Statfs_t
	if err := syscall.Statfs("/", &st); err != nil {
		return DiskStat{}
	}
	total := int64(st.Bsize) * int64(st.Blocks)
	free := int64(st.Bsize) * int64(st.Bavail)
	return DiskStat{Total: total, Used: total - free, Free: free}
}

// mountPoint reports whether path is where another volume is mounted, such
// as a disk image or a VM's share in the home folder: that is another disk,
// whose usage is not the home folder's.
func mountPoint(path string) bool {
	var st, parent syscall.Stat_t
	if syscall.Lstat(path, &st) != nil || syscall.Lstat(filepath.Dir(path), &parent) != nil {
		return false
	}
	return st.Dev != parent.Dev
}

// linkModes preserves Darwin's existing symlink checks exactly.
const linkModes = fs.ModeSymlink

// resolveFinal retains Darwin's longest-existing-prefix EvalSymlinks behavior.
func resolveFinal(p string) string {
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// platformCleanPath adds no extra path restrictions on Darwin.
func platformCleanPath(string) bool { return true }

// platformImportSource adds no extra restrictions on Darwin for a folder that
// is only read.
func platformImportSource(string) bool { return true }

// platformRemovalSafe leaves Darwin removal checks unchanged.
func platformRemovalSafe(string, ...context.Context) bool { return true }

// platformMeasureEntry leaves Darwin measurements unchanged.
func platformMeasureEntry(string, fs.FileInfo) bool { return true }

// userPickable leaves Darwin user-picked paths unchanged.
func userPickable(string) bool { return true }

// platformUsage retains the existing Darwin probes.
func platformUsage() *usageGuard { return probeFileUsage() }

const (
	darwinMntRdonly uint32 = 0x00000001
	darwinMntLocal  uint32 = 0x00001000
)

var (
	darwinVolumesRoot = "/Volumes"
	darwinSharedRoot  = "/Users/Shared"
	darwinStatfs      = syscall.Statfs
)

var darwinProtectedVolumeDirs = map[string]bool{
	".trashes":                 true,
	".spotlight-v100":          true,
	".fseventsd":               true,
	".documentrevisions-v100":  true,
	".temporaryitems":          true,
	".mobilebackups":           true,
	".vol":                     true,
	".file":                    true,
	".pkinstallsandboxmanager": true,
	".pkinstallsandboxmanager-systemsoftware": true,
	"backups.backupdb":                        true,
	"system":                                  true,
	"library":                                 true,
	"applications":                            true,
	"users":                                   true,
	"private":                                 true,
	"usr":                                     true,
	"bin":                                     true,
	"sbin":                                    true,
	"etc":                                     true,
	"var":                                     true,
	"tmp":                                     true,
	"cores":                                   true,
	"dev":                                     true,
	"opt":                                     true,
	"volumes":                                 true,
	"network":                                 true,
}

// darwinCustomAnchor matches abs against /Volumes/<vol>/<subdir> or /Users/Shared/<subdir>.
func darwinCustomAnchor(abs string) (anchor, rel string, isVolume bool, ok bool) {
	abs = filepath.Clean(abs)
	rawVol, resVol := filepath.Clean(darwinVolumesRoot), resolvePath(darwinVolumesRoot)
	for _, root := range []string{rawVol, resVol} {
		if root == "" || !within(abs, root) {
			continue
		}
		r, err := filepath.Rel(root, abs)
		if err != nil || r == "." || r == ".." {
			return "", "", false, false
		}
		parts := strings.Split(r, string(filepath.Separator))
		if len(parts) < 2 {
			return "", "", false, false
		}
		return filepath.Join(root, parts[0]), filepath.Join(parts[1:]...), true, true
	}
	rawShared, resShared := filepath.Clean(darwinSharedRoot), resolvePath(darwinSharedRoot)
	for _, root := range []string{rawShared, resShared} {
		if root == "" || !within(abs, root) {
			continue
		}
		r, err := filepath.Rel(root, abs)
		if err != nil || r == "." || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
			return "", "", false, false
		}
		return root, r, false, true
	}
	return "", "", false, false
}

// darwinVolumeWritableLocal checks via statfs that the nearest existing ancestor is local and writable.
func darwinVolumeWritableLocal(path string) bool {
	p := filepath.Clean(path)
	for {
		if _, err := os.Lstat(p); err == nil {
			var st syscall.Statfs_t
			if err := darwinStatfs(p, &st); err != nil {
				return false
			}
			return st.Flags&darwinMntLocal != 0 && st.Flags&darwinMntRdonly == 0
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		p = parent
	}
}

// platformCustomPath validates a custom folder path on macOS.
func platformCustomPath(path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	home := filepath.Clean(homeDir())
	resHome := resolvePath(home)
	if (home != "" && within(abs, home)) || (resHome != "" && within(abs, resHome)) {
		return true
	}
	if allowedTemp(homeDir(), os.TempDir()) {
		tmp := filepath.Clean(os.TempDir())
		resTmp := resolvePath(tmp)
		if (tmp != "" && within(abs, tmp)) || (resTmp != "" && within(abs, resTmp)) {
			return true
		}
	}
	anchor, rel, isVolume, ok := darwinCustomAnchor(abs)
	if !ok {
		return false
	}
	if isVolume {
		info, err := os.Lstat(anchor)
		if err == nil && info.Mode()&linkModes != 0 {
			return false
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return false
		}
		if !darwinVolumeWritableLocal(abs) {
			return false
		}
	}
	prefix := anchor
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		prefix = filepath.Join(prefix, part)
		info, err := os.Lstat(prefix)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				break
			}
			return false
		}
		if info.Mode()&linkModes != 0 {
			return false
		}
	}
	return true
}

// platformCustomTraversalBlocked rejects links along an external macOS custom path.
func platformCustomTraversalBlocked(abs string, stat func(string) (fs.FileInfo, error)) bool {
	anchor, rel, isVolume, ok := darwinCustomAnchor(abs)
	if !ok {
		return true
	}
	if isVolume {
		info, err := stat(anchor)
		if err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				return true
			}
		} else if info.Mode()&linkModes != 0 {
			return true
		}
	}
	prefix := anchor
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		if part == "." {
			continue
		}
		prefix = filepath.Join(prefix, part)
		info, err := stat(prefix)
		if err != nil {
			return !errors.Is(err, fs.ErrNotExist)
		}
		if info.Mode()&linkModes != 0 {
			return true
		}
	}
	return false
}

// platformExternalSafe checks an external resolved lower-cased macOS path.
func platformExternalSafe(path, home string) bool {
	if home != "" && (within(path, home) || within(home, path)) {
		return false
	}
	configDir := strings.ToLower(resolvePath(filepath.Dir(configPath())))
	if configDir != "" && (within(path, configDir) || within(configDir, path)) {
		return false
	}
	volRoot := strings.ToLower(resolvePath(darwinVolumesRoot))
	if volRoot != "" && within(path, volRoot) {
		rel := strings.TrimPrefix(strings.TrimPrefix(path, volRoot), string(filepath.Separator))
		if rel == "" {
			return false
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) < 2 || darwinProtectedVolumeDirs[parts[1]] || slices.ContainsFunc(parts[1:], appLibrary) {
			return false
		}
		return true
	}
	sharedRoot := strings.ToLower(resolvePath(darwinSharedRoot))
	if sharedRoot != "" && path != sharedRoot && within(path, sharedRoot) {
		rel := strings.TrimPrefix(strings.TrimPrefix(path, sharedRoot), string(filepath.Separator))
		if rel == "" {
			return false
		}
		parts := strings.Split(rel, string(filepath.Separator))
		if len(parts) < 1 || parts[0] == "" || parts[0] == "relocated items" || parts[0] == "previously relocated items" || slices.ContainsFunc(parts, appLibrary) {
			return false
		}
		return true
	}
	return false
}

// platformCustomRemovalSafe leaves Darwin custom removal checks unchanged.
func platformCustomRemovalSafe(string, ...context.Context) bool { return true }
