package config

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
)

const Version = "1.0.0"

// Config holds runtime server configuration.
type Config struct {
	Host        string
	Port        int
	DataDir     string
	FFmpegPath  string
	FFprobePath string
	HWAccel     string
	Workers     int
	AdminUser   string
	AdminPass   string
}

// DefaultConfig returns sensible cross-platform defaults.
func DefaultConfig() Config {
	workers := runtime.NumCPU()
	if workers > 4 {
		workers = 4
	}
	if workers < 2 {
		workers = 2
	}
	return Config{
		Host:    "0.0.0.0",
		Port:    8086,
		DataDir: "./vidlibrary-data",
		HWAccel: "none",
		Workers: workers,
	}
}

// LibraryDBPath returns the path to the main library SQLite database.
func (c Config) LibraryDBPath() string {
	return filepath.Join(c.DataDir, "library.db")
}

// ChatDBPath returns the path to the separate public chat SQLite database.
func (c Config) ChatDBPath() string {
	return filepath.Join(c.DataDir, "chat.db")
}

// ThumbsDir returns the directory for cached JPEG video thumbnails.
func (c Config) ThumbsDir() string {
	return filepath.Join(c.DataDir, "thumbs")
}

// ResolveBinary finds ffmpeg/ffprobe in priority order:
// 1. explicit CLI flag, 2. directory next to executable, 3. system PATH.
func ResolveBinary(explicit, baseName string) string {
	if explicit = strings.TrimSpace(explicit); explicit != "" {
		return explicit
	}
	exeName := baseName
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(exeName), ".exe") {
		exeName += ".exe"
	}
	if exe, err := os.Executable(); err == nil {
		cand := filepath.Join(filepath.Dir(exe), exeName)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand
		}
	}
	if p, err := exec.LookPath(exeName); err == nil {
		return p
	}
	return ""
}

// DetectLANIPs returns sorted non-loopback IPv4 addresses for LAN URL display.
func DetectLANIPs() []string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := make(map[string]struct{})
	var ips []string
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			}
			if ip == nil || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil {
				continue
			}
			s := ip4.String()
			if _, ok := seen[s]; !ok {
				seen[s] = struct{}{}
				ips = append(ips, s)
			}
		}
	}
	sort.Strings(ips)
	return ips
}
