package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"vidlibrary/internal/auth"
	"vidlibrary/internal/config"
	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
	"vidlibrary/internal/scanner"
	"vidlibrary/internal/web"
)

func main() {
	cfg := config.DefaultConfig()

	flag.StringVar(&cfg.Host, "host", cfg.Host, "HTTP listen host (0.0.0.0 for LAN access)")
	flag.IntVar(&cfg.Port, "port", cfg.Port, "HTTP listen port")
	flag.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Directory for library.db, chat.db, and cached thumbnails")
	flag.StringVar(&cfg.FFmpegPath, "ffmpeg", "", "Explicit path to ffmpeg binary")
	flag.StringVar(&cfg.FFprobePath, "ffprobe", "", "Explicit path to ffprobe binary")
	flag.StringVar(&cfg.HWAccel, "hwaccel", cfg.HWAccel, "FFmpeg hardware acceleration (none, qsv, d3d11va, dxva2, cuda, vaapi, rkmpp, drm)")
	flag.IntVar(&cfg.Workers, "workers", cfg.Workers, "Concurrent worker count for ffprobe and batch thumbnails")
	flag.StringVar(&cfg.AdminUser, "admin-user", "", "Optional initial admin username (only used on empty DB)")
	flag.StringVar(&cfg.AdminPass, "admin-pass", "", "Optional initial admin password (only used on empty DB)")
	showVersion := flag.Bool("version", false, "Print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Printf("VidLibrary v%s\n", config.Version)
		return
	}

	absDataDir, err := filepath.Abs(cfg.DataDir)
	if err == nil {
		cfg.DataDir = absDataDir
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatalf("create data-dir %s: %v", cfg.DataDir, err)
	}

	cfg.FFmpegPath = config.ResolveBinary(cfg.FFmpegPath, "ffmpeg")
	cfg.FFprobePath = config.ResolveBinary(cfg.FFprobePath, "ffprobe")

	ldb, err := db.OpenLibraryDB(cfg.LibraryDBPath())
	if err != nil {
		log.Fatalf("open library.db: %v", err)
	}
	defer ldb.Close()

	cdb, err := db.OpenChatDB(cfg.ChatDBPath())
	if err != nil {
		log.Fatalf("open chat.db: %v", err)
	}
	defer cdb.Close()

	// Optional headless admin bootstrap via CLI flags when database has zero users.
	if cnt, err := ldb.CountUsers(); err == nil && cnt == 0 && strings.TrimSpace(cfg.AdminUser) != "" && cfg.AdminPass != "" {
		hash, err := auth.HashPassword(cfg.AdminPass)
		if err != nil {
			log.Fatalf("bootstrap admin password: %v", err)
		}
		if _, err := ldb.CreateUser(cfg.AdminUser, cfg.AdminUser, hash, "admin"); err != nil {
			log.Fatalf("bootstrap admin user: %v", err)
		}
		log.Printf("Created initial admin user %q from CLI flags.", cfg.AdminUser)
	}

	authMgr := auth.NewManager(ldb)
	thumbs := media.NewThumbGenerator(cfg.FFmpegPath, cfg.ThumbsDir(), cfg.HWAccel)
	sc := scanner.New(ldb, cfg.FFprobePath, thumbs, cfg.Workers)
	srv := web.NewServer(cfg, ldb, cdb, authMgr, sc, thumbs)

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	httpServer := &http.Server{
		Addr:              addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
	}

	fmt.Printf("\nVidLibrary v%s\n", config.Version)
	fmt.Printf("  Local UI:    http://127.0.0.1:%d\n", cfg.Port)
	if cfg.Host == "0.0.0.0" || cfg.Host == "" || cfg.Host == "::" {
		for _, ip := range config.DetectLANIPs() {
			fmt.Printf("  LAN URL:     http://%s:%d\n", ip, cfg.Port)
		}
	}
	fmt.Printf("  Data Dir:    %s\n", cfg.DataDir)
	fmt.Printf("  Library DB:  %s\n", cfg.LibraryDBPath())
	fmt.Printf("  Chat DB:     %s\n", cfg.ChatDBPath())
	if cfg.FFmpegPath != "" {
		fmt.Printf("  FFmpeg:      %s (hwaccel=%s)\n", cfg.FFmpegPath, cfg.HWAccel)
	} else {
		fmt.Printf("  FFmpeg:      NOT FOUND (direct MP4 play only; thumbnails/remux disabled)\n")
	}
	if cfg.FFprobePath != "" {
		fmt.Printf("  FFprobe:     %s\n", cfg.FFprobePath)
	} else {
		fmt.Printf("  FFprobe:     NOT FOUND (duration/codec probing disabled)\n")
	}
	fmt.Println("Press Ctrl+C to stop.")

	go func() {
		if err := httpServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("listen %s: %v", addr, err)
		}
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	fmt.Println("\nShutting down VidLibrary...")
	sc.Cancel()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(ctx)
}
