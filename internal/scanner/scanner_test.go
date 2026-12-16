package scanner

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
)

func TestNaturalSortKey(t *testing.T) {
	k2 := NaturalSortKey("2 - Arrival in Istanbul")
	k10 := NaturalSortKey("10 - Over a Cup of Cay")
	if !(k2 < k10) {
		t.Fatalf("expected %q < %q", k2, k10)
	}
}

func TestScannerCoursesSubtitlesArtifactsAndToggle(t *testing.T) {
	tmp := t.TempDir()
	rootDir := filepath.Join(tmp, "Tutorial_Engg")

	// Build a mini realistic layout mirroring D:\Tutorial_Engg
	files := []string{
		"Aspen HYSYS/1 - Intro/1 - Welcome.mp4",
		"Aspen HYSYS/1 - Intro/1 - Welcome.srt",
		"Aspen HYSYS/1 - Intro/1 - Welcome.vtt",
		"Aspen HYSYS/1 - Intro/1 - Slides.pdf",
		"Aspen HYSYS/2 - Fluid Packages/2 - Basics.mp4",
		"Aspen HYSYS/10 - Advanced/10 - Case Study.mp4",
		"Aspen HYSYS/10 - Advanced/10 - Audio Notes.mp3",
		"Chiller_Vids/clip1.mp4",
		"Chiller_Vids/clip2.mp4",
		"LegacyFlashOnly/module.swf",
		"loose_root_video.mp4",
	}
	for _, rel := range files {
		full := filepath.Join(rootDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("dummy"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	ldb, err := db.OpenLibraryDB(filepath.Join(tmp, "library.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer ldb.Close()

	root, err := ldb.AddLibraryRoot(rootDir, "Engineering", "courses")
	if err != nil {
		t.Fatal(err)
	}

	sc := New(ldb, "", media.NewThumbGenerator("", filepath.Join(tmp, "thumbs"), "none"), 2)
	if err := sc.ScanRootSync(context.Background(), root.ID); err != nil {
		t.Fatalf("ScanRootSync: %v", err)
	}

	// Expect 2 courses: "Aspen HYSYS" and "Chiller_Vids" (LegacyFlashOnly skipped!).
	courses, err := ldb.ListCourses(db.CourseFilter{UserID: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(courses) != 2 {
		t.Fatalf("expected 2 courses, got %d: %+v", len(courses), courses)
	}

	// Verify natural sorting inside Aspen HYSYS: "1 - Intro", "2 - Fluid Packages", "10 - Advanced"
	aspenID := courses[0].ID
	vids, total, err := ldb.ListVideos(db.VideoFilter{UserID: 1, CourseID: &aspenID, Sort: "course"})
	if err != nil || total != 3 {
		t.Fatalf("expected 3 videos in Aspen HYSYS, got %d err=%v", total, err)
	}
	if vids[0].SectionName != "1 - Intro" || vids[1].SectionName != "2 - Fluid Packages" || vids[2].SectionName != "10 - Advanced" {
		t.Fatalf("natural sort failed: %q, %q, %q", vids[0].SectionName, vids[1].SectionName, vids[2].SectionName)
	}

	// Verify subtitle deduplication (.vtt preferred over identical-stem .srt)
	v0, err := ldb.GetVideo(vids[0].ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(v0.Subtitles) != 1 || v0.Subtitles[0].Format != "vtt" {
		t.Fatalf("expected 1 preferred .vtt subtitle, got %+v", v0.Subtitles)
	}

	// Verify companion artifacts (PDF + MP3, both inline-capable)
	arts, err := ldb.ListArtifactsByCourse(aspenID)
	if err != nil || len(arts) != 2 {
		t.Fatalf("expected 2 artifacts in Aspen HYSYS, got %d err=%v", len(arts), err)
	}
	for _, a := range arts {
		if !a.CanInline {
			t.Fatalf("expected PDF/MP3 artifact to allow inline view/play: %+v", a)
		}
	}

	// Verify loose root video is Uncategorised
	uncat, uncatTotal, err := ldb.ListVideos(db.VideoFilter{UserID: 1, OnlyUncat: true})
	if err != nil || uncatTotal != 1 || uncat[0].Filename != "loose_root_video.mp4" {
		t.Fatalf("expected 1 loose uncategorised video, got %d: %+v", uncatTotal, uncat)
	}

	// Admin toggles Chiller_Vids -> Uncategorised
	if err := ldb.SetFolderOverride(root.ID, "Chiller_Vids", "uncategorised"); err != nil {
		t.Fatalf("SetFolderOverride: %v", err)
	}
	courses2, _ := ldb.ListCourses(db.CourseFilter{UserID: 1})
	if len(courses2) != 1 {
		t.Fatalf("expected 1 course after toggling Chiller_Vids, got %d", len(courses2))
	}
	_, uncatTotal2, _ := ldb.ListVideos(db.VideoFilter{UserID: 1, OnlyUncat: true})
	if uncatTotal2 != 3 {
		t.Fatalf("expected 3 uncategorised videos after toggle, got %d", uncatTotal2)
	}

	// Rescan must respect the persisted folder override!
	if err := sc.ScanRootSync(context.Background(), root.ID); err != nil {
		t.Fatal(err)
	}
	courses3, _ := ldb.ListCourses(db.CourseFilter{UserID: 1})
	if len(courses3) != 1 {
		t.Fatalf("expected persisted override to keep 1 course after rescan, got %d", len(courses3))
	}
}
