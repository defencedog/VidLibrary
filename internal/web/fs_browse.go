package web

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

// DirEntry represents a directory node for the Admin host folder picker.
type DirEntry struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// FSListResponse returns browsable host directories and quick shortcuts.
type FSListResponse struct {
	Path      string     `json:"path"`
	Parent    string     `json:"parent,omitempty"`
	OS        string     `json:"os"`
	Shortcuts []DirEntry `json:"shortcuts,omitempty"`
	Entries   []DirEntry `json:"entries"`
}

func listHostDirs(reqPath string) (FSListResponse, error) {
	resp := FSListResponse{
		OS:        runtime.GOOS,
		Shortcuts: discoverShortcuts(),
		Entries:   []DirEntry{},
	}

	reqPath = strings.TrimSpace(reqPath)
	if reqPath == "" {
		if runtime.GOOS == "windows" {
			resp.Entries = listWindowsDrives()
			return resp, nil
		}
		reqPath = string(filepath.Separator)
	}

	clean := filepath.Clean(reqPath)
	// On Windows, "D:" needs a trailing slash to become "D:\"
	if runtime.GOOS == "windows" && len(clean) == 2 && clean[1] == ':' {
		clean += `\`
	}
	resp.Path = clean
	parent := filepath.Dir(clean)
	if parent != clean {
		resp.Parent = parent
	} else if runtime.GOOS == "windows" {
		// Allow stepping up from drive root (D:\) back to drive list ("")
		resp.Parent = ""
	}

	entries, err := os.ReadDir(clean)
	if err != nil {
		return resp, err
	}

	var dirs []DirEntry
	for _, de := range entries {
		name := de.Name()
		if strings.HasPrefix(name, ".") || strings.EqualFold(name, "$RECYCLE.BIN") || strings.EqualFold(name, "System Volume Information") {
			continue
		}
		isDir := de.IsDir()
		full := filepath.Join(clean, name)
		if !isDir && de.Type()&os.ModeSymlink != 0 {
			if fi, err := os.Stat(full); err == nil && fi.IsDir() {
				isDir = true
			}
		}
		if isDir {
			dirs = append(dirs, DirEntry{Name: name, Path: full})
		}
	}
	sort.Slice(dirs, func(i, j int) bool {
		return strings.ToLower(dirs[i].Name) < strings.ToLower(dirs[j].Name)
	})
	resp.Entries = dirs
	return resp, nil
}

func listWindowsDrives() []DirEntry {
	var out []DirEntry
	for c := 'A'; c <= 'Z'; c++ {
		root := string(c) + `:\`
		if fi, err := os.Stat(root); err == nil && fi.IsDir() {
			out = append(out, DirEntry{Name: string(c) + ":", Path: root})
		}
	}
	return out
}

func discoverShortcuts() []DirEntry {
	var out []DirEntry
	if runtime.GOOS == "windows" {
		out = append(out, DirEntry{Name: "Drives", Path: ""})
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			out = append(out, DirEntry{Name: "Home", Path: home})
		}
		return out
	}
	out = append(out, DirEntry{Name: "/", Path: "/"})
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		out = append(out, DirEntry{Name: "Home", Path: home})
	}
	for _, p := range []string{"/mnt", "/media"} {
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			out = append(out, DirEntry{Name: p, Path: p})
		}
	}
	return out
}
