package main

import (
	"path"
	"slices"
	"strings"
	"time"
)

// procInfo is one process identity and its readable usage metadata.
type procInfo struct {
	Pid, PPid          uint32
	Exe, Name, CmdLine string
	Created            time.Time
}

// windowsSystemPath identifies protected system executables after resolving both paths.
func windowsSystemPath(exe, root string, resolve func(string) string) bool {
	exe, root = resolve(exe), resolve(root)
	// Unknown identities cannot safely be offered a close request.
	if exe == "" || root == "" {
		return true
	}
	exe = path.Clean(strings.ReplaceAll(exe, `\`, "/"))
	root = path.Clean(strings.ReplaceAll(root, `\`, "/"))
	return strings.EqualFold(exe, root) || strings.HasPrefix(strings.ToLower(exe), strings.ToLower(strings.TrimRight(root, "/"))+"/") // slash-ok: compares normalized Windows paths on every host
}

// windowsLocalPath accepts only absolute DOS drive paths, with no stream or shell wildcard.
func windowsLocalPath(p string) bool {
	return len(p) >= 3 && ((p[0] >= 'A' && p[0] <= 'Z') || (p[0] >= 'a' && p[0] <= 'z')) && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && !strings.ContainsAny(p[2:], ":\x00*?\"")
}

// windowsArgumentPaths extracts absolute path tokens and flag values after native command-line decoding.
func windowsArgumentPaths(args []string) []string {
	var paths []string
	for _, p := range args {
		if strings.HasPrefix(p, "-") {
			if i := strings.IndexByte(p, '='); i >= 0 {
				p = p[i+1:]
			}
		}
		// Usage roots accept absolute namespaces too; local forms are normalized by the guard.
		if len(p) >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') || strings.HasPrefix(p, `\\`) || strings.HasPrefix(p, "//") || strings.HasPrefix(p, `\??\`) {
			paths = append(paths, p)
		}
	}
	return paths
}

// windowsUsagePath normalizes local process namespaces; cleanup inputs retain stricter rules.
func windowsUsagePath(path string) string {
	for _, prefix := range []string{`\\?\`, `\\.\`, `\??\`} {
		if strings.HasPrefix(path, prefix) {
			path = strings.TrimPrefix(path, prefix)
			break
		}
	}
	if !windowsLocalPath(path) {
		return ""
	}
	return path
}

// windowsProtectedVolumeDirs lists lower-cased top-level folder names blocked on any Windows drive.
var windowsProtectedVolumeDirs = map[string]bool{
	"$recycle.bin":              true,
	"system volume information": true,
	"$windows.~bt":              true,
	"$windows.~ws":              true,
	"$sysreset":                 true,
	"$winreagent":               true,
	"windows.old":               true,
	"recovery":                  true,
	"boot":                      true,
	"efi":                       true,
	"msocache":                  true,
	"config.msi":                true,
	"perflogs":                  true,
	"windowsapps":               true,
	"wpsystem":                  true,
	"wudownloadcache":           true,
	"windows":                   true,
	"program files":             true,
	"program files (x86)":       true,
	"programdata":               true,
	"documents and settings":    true,
	"inetpub":                   true,
}

// withinSlash reports whether p equals dir or sits below dir using forward-slash boundaries.
func withinSlash(p, dir string) bool {
	if p == "" || dir == "" {
		return false
	}
	dir = strings.TrimSuffix(dir, "/")               // slash-ok: compares normalized Windows slash paths on every host
	return p == dir || strings.HasPrefix(p, dir+"/") // slash-ok: compares normalized Windows slash paths on every host
}

// normalizeWindowsSlashPath normalizes a local DOS drive path into lower-case slash form and path segments.
func normalizeWindowsSlashPath(p string) (drive, full string, parts []string, ok bool) {
	if !windowsLocalPath(p) {
		return "", "", nil, false
	}
	drive = strings.ToLower(p[:2])
	rest := strings.ReplaceAll(p[2:], `\`, "/")
	cleaned := strings.ToLower(path.Clean(rest))
	full = drive + cleaned
	rel := strings.TrimPrefix(cleaned, "/")
	if rel != "" {
		parts = strings.Split(rel, "/") // slash-ok: parses normalized Windows slash paths on every host
	}
	return drive, full, parts, true
}

// windowsExternalSafe validates a resolved Windows path outside the user's home profile for custom folders.
func windowsExternalSafe(resolvedPath, resolvedHome, winRoot string, envDirs, envTrees []string) bool {
	_, full, parts, ok := normalizeWindowsSlashPath(resolvedPath)
	if !ok || len(parts) == 0 {
		return false
	}
	winDrive, winFull, _, winOK := normalizeWindowsSlashPath(winRoot)
	if !winOK {
		return false
	}
	if homeDrive, homeFull, homeParts, homeOK := normalizeWindowsSlashPath(resolvedHome); homeOK {
		if withinSlash(full, homeFull) || withinSlash(homeFull, full) {
			return false
		}
		if len(homeParts) == 2 && homeParts[0] == "users" {
			usersDir := homeDrive + "/users" // slash-ok: compares normalized Windows slash paths on every host
			if withinSlash(full, usersDir) || withinSlash(usersDir, full) {
				return false
			}
		}
	}
	if withinSlash(full, winFull) || withinSlash(winFull, full) {
		return false
	}
	sysUsers := winDrive + "/users" // slash-ok: compares normalized Windows slash paths on every host
	if withinSlash(full, sysUsers) || withinSlash(sysUsers, full) {
		return false
	}
	if windowsProtectedVolumeDirs[parts[0]] || strings.HasPrefix(parts[0], "onedrive") {
		return false
	}
	if slices.ContainsFunc(parts, appLibrary) {
		return false
	}
	for _, dir := range envDirs {
		if _, dirFull, _, ok := normalizeWindowsSlashPath(dir); ok && (full == dirFull || withinSlash(dirFull, full)) {
			return false
		}
	}
	for _, tree := range envTrees {
		if _, treeFull, _, ok := normalizeWindowsSlashPath(tree); ok && (withinSlash(full, treeFull) || withinSlash(treeFull, full)) {
			return false
		}
	}
	return true
}
