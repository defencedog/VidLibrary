package scanner

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"vidlibrary/internal/db"
	"vidlibrary/internal/media"
)

// ScanStatus describes the current background scan or thumbnail job progress.
type ScanStatus struct {
	Running     bool   `json:"running"`
	JobType     string `json:"job_type"` // "", "scan", "thumbs"
	Phase       string `json:"phase"`    // "idle", "walking", "probing", "thumbs", "done", "error"
	Message     string `json:"message"`
	CurrentRoot string `json:"current_root,omitempty"`
	Processed   int    `json:"processed"`
	Total       int    `json:"total"`
	NewVideos   int    `json:"new_videos"`
	Artifacts   int    `json:"artifacts"`
	Errors      int    `json:"errors"`
	StartedAt   int64  `json:"started_at,omitempty"`
	FinishedAt  int64  `json:"finished_at,omitempty"`
}

// Scanner coordinates non-destructive library indexing, ffprobe metadata probing, and batch thumbnails.
type Scanner struct {
	ldb         *db.LibraryDB
	ffprobePath string
	thumbs      *media.ThumbGenerator
	workers     int

	mu      sync.Mutex
	status  ScanStatus
	cancel  context.CancelFunc
	subs    map[chan ScanStatus]struct{}
	subsMu  sync.Mutex
}

func New(ldb *db.LibraryDB, ffprobePath string, thumbs *media.ThumbGenerator, workers int) *Scanner {
	if workers < 1 {
		workers = 2
	}
	return &Scanner{
		ldb:         ldb,
		ffprobePath: ffprobePath,
		thumbs:      thumbs,
		workers:     workers,
		status:      ScanStatus{Phase: "idle", Message: "Idle"},
		subs:        make(map[chan ScanStatus]struct{}),
	}
}

func (s *Scanner) Status() ScanStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *Scanner) Subscribe() chan ScanStatus {
	ch := make(chan ScanStatus, 16)
	s.subsMu.Lock()
	s.subs[ch] = struct{}{}
	s.subsMu.Unlock()
	ch <- s.Status()
	return ch
}

func (s *Scanner) Unsubscribe(ch chan ScanStatus) {
	s.subsMu.Lock()
	delete(s.subs, ch)
	s.subsMu.Unlock()
	close(ch)
}

func (s *Scanner) setStatus(fn func(*ScanStatus)) {
	s.mu.Lock()
	fn(&s.status)
	snap := s.status
	s.mu.Unlock()

	s.subsMu.Lock()
	for ch := range s.subs {
		select {
		case ch <- snap:
		default:
		}
	}
	s.subsMu.Unlock()
}

// StartScan launches an incremental background scan for a specific root (rootID > 0) or all roots (rootID == 0).
func (s *Scanner) StartScan(rootID int64) error {
	s.mu.Lock()
	if s.status.Running {
		s.mu.Unlock()
		return fmt.Errorf("a %s job is already running", s.status.JobType)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.status = ScanStatus{
		Running:   true,
		JobType:   "scan",
		Phase:     "walking",
		Message:   "Starting library scan...",
		StartedAt: time.Now().Unix(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.cancel = nil
			s.mu.Unlock()
		}()
		s.runScan(ctx, rootID)
	}()
	return nil
}

// ScanRootSync runs a synchronous full scan (Phase 1 walk + Phase 2 probe) — primarily used in tests.
func (s *Scanner) ScanRootSync(ctx context.Context, rootID int64) error {
	s.runScan(ctx, rootID)
	st := s.Status()
	if st.Phase == "error" {
		return fmt.Errorf("%s", st.Message)
	}
	return nil
}

// StartThumbBatch launches a background worker pool to generate JPEG thumbnails for all videos missing thumbnails.
func (s *Scanner) StartThumbBatch() error {
	s.mu.Lock()
	if s.status.Running {
		s.mu.Unlock()
		return fmt.Errorf("a %s job is already running", s.status.JobType)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	s.status = ScanStatus{
		Running:   true,
		JobType:   "thumbs",
		Phase:     "thumbs",
		Message:   "Finding videos missing thumbnails...",
		StartedAt: time.Now().Unix(),
	}
	s.mu.Unlock()

	go func() {
		defer func() {
			cancel()
			s.mu.Lock()
			s.cancel = nil
			s.mu.Unlock()
		}()
		s.runThumbBatch(ctx)
	}()
	return nil
}

func (s *Scanner) Cancel() {
	s.mu.Lock()
	if s.cancel != nil {
		s.cancel()
	}
	s.mu.Unlock()
}

type walkedFile struct {
	absPath   string
	relSlash  string
	filename  string
	ext       string
	sizeBytes int64
	mtimeUnix int64
	dirPath   string
}

func (s *Scanner) runScan(ctx context.Context, rootID int64) {
	var roots []db.LibraryRoot
	if rootID > 0 {
		r, err := s.ldb.GetLibraryRoot(rootID)
		if err != nil {
			s.setStatus(func(st *ScanStatus) {
				st.Running = false
				st.Phase = "error"
				st.Message = fmt.Sprintf("root not found: %v", err)
				st.FinishedAt = time.Now().Unix()
			})
			return
		}
		roots = []db.LibraryRoot{*r}
	} else {
		var err error
		roots, err = s.ldb.ListLibraryRoots()
		if err != nil {
			s.setStatus(func(st *ScanStatus) {
				st.Running = false
				st.Phase = "error"
				st.Message = fmt.Sprintf("list roots: %v", err)
				st.FinishedAt = time.Now().Unix()
			})
			return
		}
	}

	if len(roots) == 0 {
		s.setStatus(func(st *ScanStatus) {
			st.Running = false
			st.Phase = "done"
			st.Message = "No library directories configured yet."
			st.FinishedAt = time.Now().Unix()
		})
		return
	}

	totalNewVideos := 0
	totalArtifacts := 0
	totalErrors := 0

	// Phase 1: Fast filesystem walk + incremental upsert
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		if !root.Enabled {
			continue
		}
		s.setStatus(func(st *ScanStatus) {
			st.Phase = "walking"
			st.CurrentRoot = root.Path
			st.Message = fmt.Sprintf("Walking %s...", root.Label)
		})

		newV, artN, err := s.walkAndUpsertRoot(ctx, root)
		if err != nil {
			totalErrors++
			s.setStatus(func(st *ScanStatus) {
				st.Errors = totalErrors
				st.Message = fmt.Sprintf("Error scanning %s: %v", root.Label, err)
			})
			continue
		}
		totalNewVideos += newV
		totalArtifacts += artN
		_ = s.ldb.TouchLibraryRootScan(root.ID)
	}

	_ = s.ldb.RecomputeAllCourseStats()

	// Phase 2: Background ffprobe on unprobed videos
	if ctx.Err() == nil && s.ffprobePath != "" {
		probeErrs := s.probeUnprobed(ctx)
		totalErrors += probeErrs
		_ = s.ldb.RecomputeAllCourseStats()
	}

	s.setStatus(func(st *ScanStatus) {
		st.Running = false
		if ctx.Err() != nil {
			st.Phase = "done"
			st.Message = "Scan cancelled."
		} else {
			st.Phase = "done"
			st.NewVideos = totalNewVideos
			st.Artifacts = totalArtifacts
			st.Errors = totalErrors
			st.Message = fmt.Sprintf("Scan complete (%d new/updated videos, %d companion artifacts, %d errors).", totalNewVideos, totalArtifacts, totalErrors)
		}
		st.FinishedAt = time.Now().Unix()
	})
}

func (s *Scanner) walkAndUpsertRoot(ctx context.Context, root db.LibraryRoot) (newVideos int, artifactCount int, err error) {
	fi, err := os.Stat(root.Path)
	if err != nil || !fi.IsDir() {
		return 0, 0, fmt.Errorf("directory unavailable (drive offline?): %s", root.Path)
	}

	overrides, err := s.ldb.GetFolderOverrides(root.ID)
	if err != nil {
		return 0, 0, err
	}

	var videos []walkedFile
	var artifacts []walkedFile
	subsByDir := make(map[string][]string)

	walkErr := filepath.WalkDir(root.Path, func(p string, d fs.DirEntry, werr error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if werr != nil {
			return nil // skip unreadable file/folder gracefully
		}
		name := d.Name()
		if d.IsDir() {
			if p != root.Path && (strings.HasPrefix(name, ".") || strings.EqualFold(name, "$RECYCLE.BIN") || strings.EqualFold(name, "System Volume Information")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(name, ".") {
			return nil
		}

		ext := strings.ToLower(filepath.Ext(name))
		if media.IsSubtitleExt(name) {
			dir := filepath.Dir(p)
			subsByDir[dir] = append(subsByDir[dir], p)
			return nil
		}

		isVid := media.IsVideoExt(name)
		artKind := ""
		if !isVid {
			artKind = media.ArtifactKind(name)
		}
		if !isVid && artKind == "" {
			return nil
		}

		info, ierr := d.Info()
		if ierr != nil {
			return nil
		}
		rel, rerr := filepath.Rel(root.Path, p)
		if rerr != nil {
			return nil
		}
		wf := walkedFile{
			absPath:   p,
			relSlash:  filepath.ToSlash(rel),
			filename:  name,
			ext:       ext,
			sizeBytes: info.Size(),
			mtimeUnix: info.ModTime().Unix(),
			dirPath:   filepath.Dir(p),
		}
		if isVid {
			videos = append(videos, wf)
		} else {
			artifacts = append(artifacts, wf)
		}
		return nil
	})
	if walkErr != nil {
		return 0, 0, walkErr
	}

	// Determine which top-level folders qualify as courses.
	folderHasContent := make(map[string]bool)
	for _, wf := range videos {
		if top, _, ok := splitTopFolder(wf.relSlash); ok {
			folderHasContent[top] = true
		}
	}
	for _, wf := range artifacts {
		if top, _, ok := splitTopFolder(wf.relSlash); ok {
			folderHasContent[top] = true
		}
	}

	now := time.Now().Unix()
	tx, err := s.ldb.SQL.Begin()
	if err != nil {
		return 0, 0, err
	}
	defer tx.Rollback()

	// Preload existing video metadata for incremental skip.
	type existingVid struct {
		id        int64
		sizeBytes int64
		mtimeUnix int64
		probed    int
	}
	existingVideos := make(map[string]existingVid)
	rows, err := tx.Query(`SELECT id, file_path, size_bytes, mtime_unix, probed FROM videos WHERE root_id = ?`, root.ID)
	if err != nil {
		return 0, 0, err
	}
	for rows.Next() {
		var p string
		var ev existingVid
		if err := rows.Scan(&ev.id, &p, &ev.sizeBytes, &ev.mtimeUnix, &ev.probed); err == nil {
			existingVideos[p] = ev
		}
	}
	rows.Close()

	// Upsert courses for top-level folders whose effective mode is "course".
	courseIDByTop := make(map[string]int64)
	activeCourseDirs := make(map[string]struct{})
	for top := range folderHasContent {
		effMode := effectiveFolderMode(root.ScanMode, overrides, top)
		if effMode != "course" {
			continue
		}
		dirPath := filepath.Join(root.Path, filepath.FromSlash(top))
		activeCourseDirs[dirPath] = struct{}{}
		_, err := tx.Exec(`
			INSERT INTO courses (root_id, name, dir_path, rel_path, missing_flag, created_at, updated_at)
			VALUES (?, ?, ?, ?, 0, ?, ?)
			ON CONFLICT(dir_path) DO UPDATE SET
				name = excluded.name,
				rel_path = excluded.rel_path,
				missing_flag = 0,
				updated_at = excluded.updated_at`,
			root.ID, top, dirPath, top, now, now,
		)
		if err != nil {
			return 0, 0, err
		}
		var cid int64
		if err := tx.QueryRow(`SELECT id FROM courses WHERE dir_path = ?`, dirPath).Scan(&cid); err != nil {
			return 0, 0, err
		}
		courseIDByTop[top] = cid
	}

	// Mark courses under this root that are no longer active courses as missing (or delete if overridden).
	cRows, err := tx.Query(`SELECT id, dir_path, rel_path FROM courses WHERE root_id = ?`, root.ID)
	if err != nil {
		return 0, 0, err
	}
	var missingCourses []int64
	for cRows.Next() {
		var cid int64
		var dp, rp string
		if err := cRows.Scan(&cid, &dp, &rp); err == nil {
			if _, ok := activeCourseDirs[dp]; !ok {
				missingCourses = append(missingCourses, cid)
			}
		}
	}
	cRows.Close()
	for _, cid := range missingCourses {
		_, _ = tx.Exec(`UPDATE courses SET missing_flag = 1, updated_at = ? WHERE id = ?`, now, cid)
	}

	// Upsert videos + subtitles.
	seenVideos := make(map[string]struct{}, len(videos))
	for i, wf := range videos {
		seenVideos[wf.absPath] = struct{}{}
		top, subRel, hasTop := splitTopFolder(wf.relSlash)
		var courseID any = nil
		folderRel := ""
		sectionName := ""
		if hasTop {
			folderRel = top
			if cid, ok := courseIDByTop[top]; ok {
				courseID = cid
				secDir := filepath.ToSlash(filepath.Dir(subRel))
				if secDir != "." && secDir != "" {
					sectionName = strings.ReplaceAll(secDir, "/", " / ")
				}
			} else {
				secDir := filepath.ToSlash(filepath.Dir(wf.relSlash))
				if secDir != "." && secDir != "" {
					sectionName = strings.ReplaceAll(secDir, "/", " / ")
				}
			}
		}

		title := CleanTitle(wf.filename)
		secSort := NaturalSortKey(sectionName)
		titleSort := NaturalSortKey(title)
		defMode := media.DefaultPlaybackModeForExt(wf.ext)

		var vidID int64
		if ev, ok := existingVideos[wf.absPath]; ok && ev.sizeBytes == wf.sizeBytes && ev.mtimeUnix == wf.mtimeUnix {
			vidID = ev.id
			_, err = tx.Exec(`
				UPDATE videos
				SET course_id = ?, folder_rel_path = ?, section_name = ?, section_sort_key = ?,
				    title = ?, title_sort_key = ?, rel_path = ?, missing_flag = 0
				WHERE id = ?`,
				courseID, folderRel, sectionName, secSort, title, titleSort, wf.relSlash, vidID,
			)
			if err != nil {
				return 0, 0, err
			}
		} else {
			newVideos++
			_, err = tx.Exec(`
				INSERT INTO videos (
					root_id, course_id, folder_rel_path, section_name, section_sort_key,
					title, title_sort_key, filename, file_path, rel_path, ext,
					size_bytes, mtime_unix, playback_mode, probed, thumb_ready, missing_flag, added_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0, 0, ?, ?)
				ON CONFLICT(file_path) DO UPDATE SET
					course_id = excluded.course_id,
					folder_rel_path = excluded.folder_rel_path,
					section_name = excluded.section_name,
					section_sort_key = excluded.section_sort_key,
					title = excluded.title,
					title_sort_key = excluded.title_sort_key,
					rel_path = excluded.rel_path,
					size_bytes = excluded.size_bytes,
					mtime_unix = excluded.mtime_unix,
					probed = 0,
					thumb_ready = 0,
					missing_flag = 0,
					updated_at = excluded.updated_at`,
				root.ID, courseID, folderRel, sectionName, secSort,
				title, titleSort, wf.filename, wf.absPath, wf.relSlash, wf.ext,
				wf.sizeBytes, wf.mtimeUnix, defMode, now, now,
			)
			if err != nil {
				return 0, 0, err
			}
			if err := tx.QueryRow(`SELECT id FROM videos WHERE file_path = ?`, wf.absPath).Scan(&vidID); err != nil {
				return 0, 0, err
			}
		}

		// Pair subtitles from same directory + optional Subs/ or Subtitles/ subfolder.
		candSubs := collectDirSubtitles(wf.dirPath, subsByDir)
		paired := media.PairSubtitles(wf.filename, candSubs)
		if _, err := tx.Exec(`DELETE FROM subtitles WHERE video_id = ?`, vidID); err != nil {
			return 0, 0, err
		}
		for _, ps := range paired {
			def := 0
			if ps.IsDefault {
				def = 1
			}
			_, err := tx.Exec(`
				INSERT OR REPLACE INTO subtitles (video_id, file_path, format, lang_code, label, is_default)
				VALUES (?, ?, ?, ?, ?, ?)`,
				vidID, ps.FilePath, ps.Format, ps.LangCode, ps.Label, def,
			)
			if err != nil {
				return 0, 0, err
			}
		}

		if (i+1)%250 == 0 {
			s.setStatus(func(st *ScanStatus) {
				st.Processed = i + 1
				st.Total = len(videos)
				st.Message = fmt.Sprintf("Indexed %d/%d videos in %s...", i+1, len(videos), root.Label)
			})
		}
	}

	// Mark removed videos under this root as missing.
	for p, ev := range existingVideos {
		if _, ok := seenVideos[p]; !ok {
			_, _ = tx.Exec(`UPDATE videos SET missing_flag = 1, updated_at = ? WHERE id = ?`, now, ev.id)
		}
	}

	// Upsert companion artifacts & audio lessons.
	seenArt := make(map[string]struct{}, len(artifacts))
	for _, wf := range artifacts {
		seenArt[wf.absPath] = struct{}{}
		kind := media.ArtifactKind(wf.filename)
		if kind == "" {
			continue
		}
		top, subRel, hasTop := splitTopFolder(wf.relSlash)
		var courseID any = nil
		folderRel := ""
		sectionName := ""
		if hasTop {
			folderRel = top
			if cid, ok := courseIDByTop[top]; ok {
				courseID = cid
				secDir := filepath.ToSlash(filepath.Dir(subRel))
				if secDir != "." && secDir != "" {
					sectionName = strings.ReplaceAll(secDir, "/", " / ")
				}
			} else {
				secDir := filepath.ToSlash(filepath.Dir(wf.relSlash))
				if secDir != "." && secDir != "" {
					sectionName = strings.ReplaceAll(secDir, "/", " / ")
				}
			}
		}
		_, err := tx.Exec(`
			INSERT INTO artifacts (
				root_id, course_id, folder_rel_path, section_name, section_sort_key,
				filename, title_sort_key, file_path, rel_path, ext, kind, size_bytes, mtime_unix, missing_flag
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
			ON CONFLICT(file_path) DO UPDATE SET
				course_id = excluded.course_id,
				folder_rel_path = excluded.folder_rel_path,
				section_name = excluded.section_name,
				section_sort_key = excluded.section_sort_key,
				size_bytes = excluded.size_bytes,
				mtime_unix = excluded.mtime_unix,
				missing_flag = 0`,
			root.ID, courseID, folderRel, sectionName, NaturalSortKey(sectionName),
			wf.filename, NaturalSortKey(CleanTitle(wf.filename)), wf.absPath, wf.relSlash, wf.ext, kind, wf.sizeBytes, wf.mtimeUnix,
		)
		if err != nil {
			return 0, 0, err
		}
		artifactCount++
	}

	// Mark removed artifacts under this root as missing.
	aRows, err := tx.Query(`SELECT id, file_path FROM artifacts WHERE root_id = ?`, root.ID)
	if err == nil {
		var missArt []int64
		for aRows.Next() {
			var aid int64
			var ap string
			if err := aRows.Scan(&aid, &ap); err == nil {
				if _, ok := seenArt[ap]; !ok {
					missArt = append(missArt, aid)
				}
			}
		}
		aRows.Close()
		for _, aid := range missArt {
			_, _ = tx.Exec(`UPDATE artifacts SET missing_flag = 1 WHERE id = ?`, aid)
		}
	}

	if err := tx.Commit(); err != nil {
		return 0, 0, err
	}
	return newVideos, artifactCount, nil
}

func splitTopFolder(relSlash string) (top, rest string, ok bool) {
	idx := strings.IndexByte(relSlash, '/')
	if idx <= 0 {
		return "", relSlash, false
	}
	return relSlash[:idx], relSlash[idx+1:], true
}

func effectiveFolderMode(rootScanMode string, overrides map[string]string, topDir string) string {
	if m, ok := overrides[topDir]; ok {
		return m
	}
	if rootScanMode == "courses" {
		return "course"
	}
	return "uncategorised"
}

func collectDirSubtitles(videoDir string, subsByDir map[string][]string) []string {
	var out []string
	if list, ok := subsByDir[videoDir]; ok {
		out = append(out, list...)
	}
	for _, subDirName := range []string{"Subs", "subs", "Subtitles", "subtitles"} {
		cand := filepath.Join(videoDir, subDirName)
		if list, ok := subsByDir[cand]; ok {
			out = append(out, list...)
		}
	}
	return out
}

func (s *Scanner) probeUnprobed(ctx context.Context) int {
	type probeItem struct {
		id   int64
		path string
	}
	rows, err := s.ldb.SQL.Query(`SELECT id, file_path FROM videos WHERE probed = 0 AND missing_flag = 0 ORDER BY id ASC`)
	if err != nil {
		return 1
	}
	var items []probeItem
	for rows.Next() {
		var it probeItem
		if err := rows.Scan(&it.id, &it.path); err == nil {
			items = append(items, it)
		}
	}
	rows.Close()

	if len(items) == 0 {
		return 0
	}

	s.setStatus(func(st *ScanStatus) {
		st.Phase = "probing"
		st.Processed = 0
		st.Total = len(items)
		st.Message = fmt.Sprintf("Probing metadata for %d videos...", len(items))
	})

	type probeResult struct {
		id   int64
		info *media.ProbeInfo
		err  error
	}

	jobs := make(chan probeItem, s.workers*2)
	results := make(chan probeResult, s.workers*2)

	var wg sync.WaitGroup
	for w := 0; w < s.workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				if ctx.Err() != nil {
					return
				}
				info, perr := media.Probe(ctx, s.ffprobePath, it.path)
				results <- probeResult{id: it.id, info: info, err: perr}
			}
		}()
	}

	go func() {
		for _, it := range items {
			if ctx.Err() != nil {
				break
			}
			jobs <- it
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	done := 0
	errs := 0
	now := time.Now().Unix()
	for res := range results {
		done++
		if res.err != nil || res.info == nil {
			errs++
			// Mark probed=1 so we don't retry corrupt files forever on every scan.
			_, _ = s.ldb.SQL.Exec(`UPDATE videos SET probed = 1, updated_at = ? WHERE id = ?`, now, res.id)
		} else {
			aac := 0
			if res.info.AudioNeedsAAC {
				aac = 1
			}
			_, _ = s.ldb.SQL.Exec(`
				UPDATE videos
				SET duration_sec = ?, width = ?, height = ?, video_codec = ?, audio_codec = ?,
				    playback_mode = ?, audio_needs_aac = ?, probed = 1, updated_at = ?
				WHERE id = ?`,
				res.info.DurationSec, res.info.Width, res.info.Height, res.info.VideoCodec, res.info.AudioCodec,
				res.info.PlaybackMode, aac, now, res.id,
			)
		}
		if done%10 == 0 || done == len(items) {
			s.setStatus(func(st *ScanStatus) {
				st.Processed = done
				st.Total = len(items)
				st.Errors = errs
				st.Message = fmt.Sprintf("Probed %d/%d videos...", done, len(items))
			})
		}
	}
	return errs
}

func (s *Scanner) runThumbBatch(ctx context.Context) {
	type thumbItem struct {
		id       int64
		path     string
		duration float64
	}
	rows, err := s.ldb.SQL.Query(`SELECT id, file_path, duration_sec FROM videos WHERE thumb_ready = 0 AND missing_flag = 0 ORDER BY id ASC`)
	if err != nil {
		s.setStatus(func(st *ScanStatus) {
			st.Running = false
			st.Phase = "error"
			st.Message = fmt.Sprintf("query missing thumbs: %v", err)
			st.FinishedAt = time.Now().Unix()
		})
		return
	}
	var items []thumbItem
	for rows.Next() {
		var it thumbItem
		var dur sql.NullFloat64
		if err := rows.Scan(&it.id, &it.path, &dur); err == nil {
			if dur.Valid {
				it.duration = dur.Float64
			}
			items = append(items, it)
		}
	}
	rows.Close()

	if len(items) == 0 {
		s.setStatus(func(st *ScanStatus) {
			st.Running = false
			st.Phase = "done"
			st.Message = "All video thumbnails are already generated."
			st.FinishedAt = time.Now().Unix()
		})
		return
	}

	s.setStatus(func(st *ScanStatus) {
		st.Processed = 0
		st.Total = len(items)
		st.Message = fmt.Sprintf("Generating %d thumbnails...", len(items))
	})

	jobs := make(chan thumbItem, s.workers*2)
	type resItem struct {
		id  int64
		err error
	}
	results := make(chan resItem, s.workers*2)

	var wg sync.WaitGroup
	for w := 0; w < s.workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for it := range jobs {
				if ctx.Err() != nil {
					return
				}
				_, gerr := s.thumbs.Ensure(ctx, it.id, it.path, it.duration)
				results <- resItem{id: it.id, err: gerr}
			}
		}()
	}

	go func() {
		for _, it := range items {
			if ctx.Err() != nil {
				break
			}
			jobs <- it
		}
		close(jobs)
		wg.Wait()
		close(results)
	}()

	done := 0
	errs := 0
	for res := range results {
		done++
		if res.err != nil {
			errs++
		} else {
			_ = s.ldb.MarkVideoThumbReady(res.id)
		}
		if done%5 == 0 || done == len(items) {
			s.setStatus(func(st *ScanStatus) {
				st.Processed = done
				st.Total = len(items)
				st.Errors = errs
				st.Message = fmt.Sprintf("Generated %d/%d thumbnails...", done, len(items))
			})
		}
	}

	s.setStatus(func(st *ScanStatus) {
		st.Running = false
		st.Phase = "done"
		st.Message = fmt.Sprintf("Thumbnail batch finished (%d processed, %d errors).", done, errs)
		st.FinishedAt = time.Now().Unix()
	})
}
