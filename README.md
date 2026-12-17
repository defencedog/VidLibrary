<p align="center">
  <img src="assets/vidlibrary-icon.svg" alt="VidLibrary Icon" width="110" height="110">
</p>

<h1 align="center">VidLibrary</h1>

<p align="center">
  <strong>Self-Hosted Educational Video Library, Course Organizer, Taggable Streaming Server &amp; Team Chat</strong><br>
  One single pure-Go binary · Embedded responsive Web UI · Dual SQLite3 databases · Zero installation
</p>

<p align="center">
  <a href="https://github.com/defencedog/VidLibrary/releases/latest">
    <img src="https://img.shields.io/github/v/release/defencedog/VidLibrary?label=Release&color=0284c7" alt="Latest Release">
  </a>
  <a href="https://github.com/defencedog/VidLibrary/releases/latest">
    <img src="https://img.shields.io/badge/Platforms-Windows%20x64%20%7C%20Linux%20ARM64%20%7C%20Linux%20x64-22c55e" alt="Platforms">
  </a>
  <a href="#-building-from-source">
    <img src="https://img.shields.io/badge/Go-CGO__ENABLED%3D0%20single%20binary-38bdf8" alt="Pure Go">
  </a>
  <a href="#-dual-sqlite3-architecture">
    <img src="https://img.shields.io/badge/Storage-SQLite3%20(library.db%20%2B%20chat.db)-f59e0b" alt="SQLite3">
  </a>
</p>

---

## 🌟 Why VidLibrary?

- 📦 **Single OS-Agnostic Binary — Zero Dependencies**
  - Compiles as one self-contained pure-Go binary (`CGO_ENABLED=0`, embedded Web UI via `//go:embed`, pure-Go SQLite3 via `modernc.org/sqlite`) for **Windows x64**, **Linux ARM64 (`aarch64` — Raspberry Pi 5, Orange Pi, Radxa)**, and **Linux x64**. Just bring your own `ffmpeg` & `ffprobe`.
- 📚 **Built for Real-World Courses & Uncategorised Folders**
  - Point Admin at folders containing hundreds of structured courses (e.g., engineering courses, language packs) or loose uncategorised clips. Every immediate subfolder automatically becomes a **Course** with naturally-sorted nested module sections (`1 -`, `2 -`, ..., `10 -`)—and Admin can toggle any folder between **Course ↔ Uncategorised** right in the UI without touching a single file on disk.
- 📄 **Companion Study Artifacts & Audio Lessons**
  - Automatically indexes course `.pdf` workbooks, slides, spreadsheets, CAD/simulation files, archives, and `.mp3`/`.m4a` audio lessons alongside each section. Every artifact is downloadable, and **`.pdf`** & **`.mp3`/audio** files include inline **Open PDF** and **Play Audio** controls.
- 🎬 **3-Tier Adaptive Streaming + Smart `.vtt`/`.srt` Subtitles**
  - Streams `.mp4`/`.webm`/`.mov` directly over HTTP Range (**zero CPU**), losslessly remuxes `.mkv`/`.flv`/`.ts` on the fly, and falls back to ultrafast FFmpeg live streaming (with optional `--hwaccel qsv`/`d3d11va`/`rkmpp`) for legacy `.wmv`/`.avi` codecs. Automatically prefers `.vtt` over identical-stem `.srt` and converts `.srt` → WebVTT on the fly (including Turkish `Windows-1254` & UTF-8 BOM support).
- 👥 **Lightweight Team Access (≤ 5 Users) + Dedicated Public Chat (`chat.db`)**
  - Login-protected multi-user access (1 Admin + up to 4 Viewers), per-user **Watch Progress & Continue Watching** (with one-tap `✕ Remove`), private-by-default **Shareable Playlists**, and a real-time **Public Chat** stored in a separate `chat.db` so Admin can flush old history anytime without touching `library.db`.
- 🌙 **Stash / Jellyfin-Inspired Dark & Light Responsive UI**
  - Clean dark theme by default with a one-click light mode toggle, responsive across desktop browsers, Android tablets, and mobile phones (works cleanly over LAN or behind Nginx + Cloudflare Tunnel).

---

## 📸 Screenshots

### 🗂️ Courses Gallery, Continue Watching, Collapsible Tag Bar & `Docs Only` Badge
![Courses Grid and Continue Watching](docs/screenshots/courses-grid.png)

### 📖 Course Detail — Naturally-Sorted Sections, Progress & Inline PDF / Audio Artifacts
![Course Detail View](docs/screenshots/course-detail.png)

### 🎬 Video Player — Active WebVTT Subtitles, Speed Controls & Up-Next Queue
![Video Player with Subtitles and Queue](docs/screenshots/video-player.png)

### 💬 Dedicated Public Chat (`chat.db`) & ⚙️ Admin Dashboard
| Public Chat (Admin Avatar & Course/Video Link Cards) | Admin Dashboard (Roots, Scan, Clean Orphans & Compact DB) |
|---|---|
| ![Public Chat Tab](docs/screenshots/public-chat.png) | ![Admin Dashboard](docs/screenshots/admin-panel.png) |

### 🩺 Admin Health Diagnostics (DB Sizes, Zero-Duration Videos & Docs-Only Courses)
![Admin Health Diagnostics](docs/screenshots/admin-health.png)

### 📱 Responsive Mobile UI, Collapsible Burger Menu & Compact Tag Bar
<p align="center">
  <img src="docs/screenshots/mobile-menu.png" alt="Mobile Responsive UI and Burger Menu" width="320">
</p>

---

## ✨ Key Capabilities

### 📂 Smart Library Scanning & Courses
- **100% Non-Destructive**: Strictly read-only against your media drives—never moves, renames, or deletes source files.
- **Per-Root Scan Modes**:
  - **`Courses` mode**: Each immediate subfolder becomes a Course (course name = directory name) with nested subfolders preserved as naturally-ordered Sections (`1 -`, `2 -`, ..., `10 -`). Loose files at the root go to **Uncategorised**.
  - **`Uncategorised` mode**: Indexes videos as standalone items without forcing Courses.
- **Instant Course ↔ Uncategorised Toggle**: Admin can move any individual folder (e.g., a folder of loose clips inside a Courses root) between **Course** and **Uncategorised** in the UI; the override persists across future rescans.
- **Fast Two-Phase Incremental Scan**: Phase 1 walks directories and upserts changed/new files in seconds (skipping unchanged `path + size + mtime`); Phase 2 probes codecs/durations concurrently via `ffprobe` with live SSE progress.
- **Lazy Thumbnails + Batch Option**: Static JPEG thumbnails are extracted lazily on first view and cached in `<data-dir>/thumbs/`, with an optional Admin button to batch-generate all missing thumbnails in the background.
- **Admin Health Diagnostics & Maintenance**: Built-in **Health** panel tracking DB/WAL sizes, orphaned thumbnail cleanup (also automatic during **Prune Missing**), one-click **Compact DB (`VACUUM`)**, zero-duration/corrupt video detection, and **Docs Only** (`0-video`) folder identification.

### 🏷️ Stash-Inspired Flat Tagging (Admin-Only)
- Clean, distraction-free **flat tags** (no color clutter) in a **collapsible, searchable Tag Bar** with an **`Untagged Only`** filter for fast catalog triage across large libraries.
- Tag **whole Courses** (automatically applies when filtering both Courses and individual Videos inside those courses) or tag **individual videos** with searchable single/bulk tagging modals.
- Rename, delete, or **merge duplicate tags** (atomically re-pointing all course and video assignments).

### 🎥 3-Tier Streaming & Subtitles
| Tier | Trigger | Behavior |
| :--- | :--- | :--- |
| ⚡ **Tier 1: Direct Play** | Browser-native `.mp4`, `.m4v`, `.webm`, `.mov` (`H.264`/`VP9`/`AV1`/`HEVC` + `AAC`/`MP3`/`Opus`) | Zero-CPU HTTP Range (`Accept-Ranges: bytes`) with instant native seeking |
| 🔀 **Tier 2: Lossless Remux** | Compatible video codec in `.mkv`, `.flv`, `.ts`, `.m2ts`, or non-native audio (`AC3`/`DTS`) | On-the-fly FFmpeg fragmented MP4 (`-c:v copy`, optional AAC audio) |
| 🎞️ **Tier 3: Live Transcode** | Legacy codecs (`.wmv`, old `.flv`, `.avi`, `.rmvb`) or manual **Fallback Stream** button | Ultrafast FFmpeg fMP4 (`libx264`, optional `--hwaccel` + automatic CPU fallback) |

- **Subtitles (`.vtt` & `.srt`)**: Auto-paired by filename stem and language suffix (`.en.srt`, `.tr.vtt`, `Subs/` subfolders). When both identical-stem `.vtt` and `.srt` exist side-by-side, `.vtt` is automatically preferred to avoid duplicate tracks. Standalone `.srt` files are converted to WebVTT on the fly with UTF-8 BOM and Turkish `Windows-1254` encoding fallback.

### 🔐 Roles, Watch Progress & Playlists
- **Mandatory Login (Max 5 Users)**: One-time Web UI setup screen creates the initial Admin account. Passwords are stored as salted **PBKDF2-HMAC-SHA256** hashes (120,000 iterations) with SHA-256 hashed `HttpOnly` session cookies.
- **Admin**: Full control over directories, scans, tags, Course ↔ Uncategorised toggles, user accounts & password resets, and `chat.db` moderation/flushing.
- **Viewer**: Read-only library access, streaming, artifact downloads/inline PDF & MP3 playback, personal watch progress (auto-resume, watched checkmarks, `✕ Remove` from Continue Watching), **personal playlists** (private by default with an optional **"Share with everyone"** toggle), and Public Chat. Viewers cannot tag videos or change passwords.

### 💬 Dedicated Public Chat (`chat.db`)
- Single shared conversation feed in the **Chat** tab with live Server-Sent Events (SSE) updates—no noisy per-video comment boxes.
- **Admin Identity**: Messages from Admin automatically display a distinct amber star avatar and **`ADMIN`** badge.
- **Course & Video Link Cards**: Attach clickable links to any Course or Video right inside chat messages (or click **Share to Chat** from any course/player page).
- **Independent Flushing**: Stored in its own `chat.db` so Admin can purge messages older than $N$ days, keep only the latest $N$ messages, or clear all history (automatically running `VACUUM`).

---

## 🚀 Quick Start

### 1. Download a Pre-Built Binary
Grab the latest release for your OS & CPU from **[GitHub Releases](https://github.com/defencedog/VidLibrary/releases/latest)**:
- **Windows x64**: `vidlibrary-windows-amd64.exe`
- **Linux ARM64 (`aarch64` — Raspberry Pi 5 / Orange Pi / Radxa)**: `vidlibrary-linux-arm64`
- **Linux x64**: `vidlibrary-linux-amd64`

### 2. Prerequisites
- **`ffmpeg` & `ffprobe`** matching your host OS/architecture, placed either:
  1. Via `--ffmpeg` / `--ffprobe` CLI flags
  2. Next to the `vidlibrary` executable
  3. On your system `PATH`

### 3. Launch the Server

**Windows (PowerShell / CMD):**
```powershell
# Default port 8086 with Intel Quick Sync hardware acceleration (falls back to CPU automatically)
.\vidlibrary-windows-amd64.exe --hwaccel qsv

# Custom port or data directory
.\vidlibrary-windows-amd64.exe --port 8086 --data-dir .\vidlibrary-data --hwaccel qsv
```

**Linux (`aarch64` / `x64`):**
```bash
chmod +x vidlibrary-linux-arm64
./vidlibrary-linux-arm64 --port 8086 --data-dir ./vidlibrary-data
```

### 4. First-Run Setup
1. Open `http://127.0.0.1:8086` (or the printed LAN URL) in your browser.
2. Create your initial **Admin** username and password on the one-time setup screen.
3. Open **Admin → Directories & Scan → + Add Directory** to browse host drives/folders and start scanning!
4. Add up to 4 additional **Viewer** accounts under **Admin → Users**.

> **🔥 Firewall & Reverse Proxy Tips:**
> - **Windows (`TinyWall` / Windows Defender)**: VidLibrary binds to `0.0.0.0:8086` for LAN/tablet access. Whitelist `vidlibrary-windows-amd64.exe` (or TCP port `8086`) if LAN devices cannot connect.
> - **Nginx / Cloudflare Tunnel**: For real-time SSE updates (`/api/chat/events` and `/api/admin/scan/events`), disable proxy buffering (`proxy_buffering off;`) on `/api/` locations in Nginx.

---

## ⚙️ CLI Flags

| Flag | Default | Description |
| :--- | :--- | :--- |
| `--host` | `0.0.0.0` | Listen address (`0.0.0.0` for LAN access, `127.0.0.1` for local-only/reverse proxy) |
| `--port` | `8086` | HTTP listen port |
| `--data-dir` | `./vidlibrary-data` | Folder storing `library.db`, `chat.db`, and cached `thumbs/` |
| `--ffmpeg` | auto | Explicit path to `ffmpeg` binary |
| `--ffprobe` | auto | Explicit path to `ffprobe` binary |
| `--hwaccel` | `none` | Optional FFmpeg decode acceleration (`qsv`, `d3d11va`, `dxva2`, `cuda`, `vaapi`, `rkmpp`, `drm`) with CPU fallback |
| `--workers` | `2..4` | Concurrent workers for `ffprobe` metadata probing and batch thumbnail generation |
| `--admin-user` | `""` | Optional headless first-run Admin username (only applied when DB has 0 users) |
| `--admin-pass` | `""` | Optional headless first-run Admin password (only applied when DB has 0 users) |
| `--version` | `false` | Print version and exit |

---

## 🗄️ Dual SQLite3 Architecture

```text
vidlibrary-data/
├── library.db   # Users (PBKDF2 hashes), sessions (SHA-256), roots, folder_overrides,
│                # courses, videos, subtitles, artifacts, tags, playlists, watch_progress
├── chat.db      # Standalone Public Chat messages (flushed & VACUUMed independently)
└── thumbs/      # Lazily generated 480px JPEG thumbnails (<video_id>.jpg)
```

---

## 🛠️ Building from Source

Requires Go 1.23+ (no CGO / no C compiler / no Node.js build chain required):

```bash
# Run checks & full test suite (includes ffmpeg/ffprobe & end-to-end API tests)
go vet ./...
go test -v ./...

# Cross-compile standalone binaries
mkdir -p dist
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/vidlibrary-windows-amd64.exe ./cmd/vidlibrary
CGO_ENABLED=0 GOOS=linux   GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o dist/vidlibrary-linux-arm64 ./cmd/vidlibrary
CGO_ENABLED=0 GOOS=linux   GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o dist/vidlibrary-linux-amd64 ./cmd/vidlibrary
```
