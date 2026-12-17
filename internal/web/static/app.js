(() => {
  'use strict';

  const state = {
    user: null,
    version: '1.0.0',
    maxUsers: 5,
    stats: {},
    roots: [],
    tags: [],
    playlists: [],
    scanStatus: { running: false, phase: 'idle', message: 'Idle' },
    chatStats: {},
    activeTab: 'courses',
    adminSubtab: 'roots',

    // Filters
    courseFilter: { q: '', rootId: '', tags: new Set(), untagged: false, tagsOpen: false, tagQuery: '', sort: 'name' },
    videoFilter: { q: '', rootId: '', uncategorised: false, tags: new Set(), untagged: false, tagsOpen: false, tagQuery: '', subtitles: false, watched: '', sort: 'course', view: 'grid', limit: 60, offset: 0 },
    selectedCourses: new Set(),
    selectedVideos: new Set(),

    // Current detail / player state
    currentCourse: null,
    currentPlaylist: null,
    watch: {
      video: null,
      queue: [],
      queueIndex: -1,
      queueTitle: '',
      sectionArtifacts: [],
      streamMode: 'direct',
      streamOffset: 0,
      autoNext: true,
      progressTimer: null,
      lastSavedSec: -1,
    },

    // Chat state
    chatMessages: [],
    chatLoaded: false,
    chatUnread: 0,
    chatDraftRef: null, // { type: 'video'|'course', id, title }
    chatES: null,
    scanES: null,
  };

  // --- Utilities ---
  const $ = (sel, root = document) => root.querySelector(sel);
  const esc = (s) => String(s ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;');

  function fmtDur(sec) {
    sec = Math.floor(Number(sec) || 0);
    if (sec <= 0) return '0:00';
    const h = Math.floor(sec / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    const pad = (n) => String(n).padStart(2, '0');
    return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
  }

  function fmtBytes(b) {
    b = Number(b) || 0;
    if (b < 1024) return `${b} B`;
    const units = ['KB', 'MB', 'GB', 'TB'];
    let i = -1;
    do { b /= 1024; i++; } while (b >= 1024 && i < units.length - 1);
    return `${b.toFixed(b >= 100 ? 0 : 1)} ${units[i]}`;
  }

  function fmtTime(unixSec) {
    if (!unixSec) return '—';
    return new Date(unixSec * 1000).toLocaleString();
  }

  function toast(msg, isError = false) {
    const el = document.createElement('div');
    el.className = 'toast' + (isError ? ' error' : '');
    el.textContent = msg;
    $('#toastContainer').appendChild(el);
    setTimeout(() => el.remove(), 3800);
  }

  async function api(url, opts = {}) {
    const init = {
      method: opts.method || 'GET',
      headers: { ...(opts.headers || {}) },
      credentials: 'same-origin',
    };
    if (opts.body !== undefined) {
      init.headers['Content-Type'] = 'application/json';
      init.body = JSON.stringify(opts.body);
    }
    const res = await fetch(url, init);
    if (res.status === 401 && !url.startsWith('/api/auth/')) {
      showAuthScreen(false);
      throw new Error('Session expired — please sign in');
    }
    let data = null;
    const ct = res.headers.get('content-type') || '';
    if (ct.includes('application/json')) {
      data = await res.json();
    } else {
      data = await res.text();
    }
    if (!res.ok) {
      throw new Error((data && data.error) || `Request failed (${res.status})`);
    }
    return data;
  }

  function isAdmin() {
    return state.user && state.user.role === 'admin';
  }

  function initialLetter(name) {
    return (String(name || '?').trim()[0] || '?').toUpperCase();
  }

  // --- Theme ---
  function initTheme() {
    const saved = localStorage.getItem('vidlibrary_theme') || 'dark';
    applyTheme(saved);
    $('#themeToggleBtn').addEventListener('click', () => {
      const next = document.documentElement.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      applyTheme(next);
    });
  }

  function applyTheme(theme) {
    document.documentElement.setAttribute('data-theme', theme);
    localStorage.setItem('vidlibrary_theme', theme);
    const icon = $('#themeToggleIcon');
    const text = $('#themeToggleText');
    if (icon) icon.textContent = theme === 'dark' ? '☀' : '☾';
    if (text) text.textContent = theme === 'dark' ? 'Light Mode' : 'Dark Mode';
  }

  function setMenuOpen(open) {
    const dd = $('#menuDropdown');
    const btn = $('#menuToggleBtn');
    if (!dd || !btn) return;
    dd.classList.toggle('hidden', !open);
    btn.classList.toggle('open', open);
    btn.setAttribute('aria-expanded', open ? 'true' : 'false');
  }

  // --- Modal Helper ---
  function openModal(title, bodyHTML, footerButtons = []) {
    $('#modalTitle').textContent = title;
    const body = $('#modalBody');
    body.innerHTML = bodyHTML;
    const footer = $('#modalFooter');
    footer.innerHTML = '';
    for (const btn of footerButtons) {
      const b = document.createElement('button');
      b.type = 'button';
      b.className = btn.cls || 'btn';
      b.textContent = btn.label;
      b.addEventListener('click', () => btn.onClick(body, closeModal));
      footer.appendChild(b);
    }
    $('#modalBackdrop').classList.remove('hidden');
    return body;
  }

  function closeModal() {
    $('#modalBackdrop').classList.add('hidden');
  }

  // --- Auth & Bootstrap ---
  async function init() {
    initTheme();
    $('#modalCloseBtn').addEventListener('click', closeModal);
    $('#modalBackdrop').addEventListener('click', (e) => {
      if (e.target === $('#modalBackdrop')) closeModal();
    });

    $('#setupForm').addEventListener('submit', handleSetupSubmit);
    $('#loginForm').addEventListener('submit', handleLoginSubmit);
    $('#logoutBtn').addEventListener('click', handleLogout);
    $('#brandHomeBtn').addEventListener('click', () => switchTab('courses'));
    $('#scanCancelBtn').addEventListener('click', async () => {
      try { await api('/api/admin/scan/cancel', { method: 'POST' }); } catch (e) { toast(e.message, true); }
    });

    for (const btn of document.querySelectorAll('.nav-tab')) {
      btn.addEventListener('click', () => switchTab(btn.dataset.tab));
    }

    // Burger menu interactions
    $('#menuToggleBtn').addEventListener('click', (e) => {
      e.stopPropagation();
      const dd = $('#menuDropdown');
      setMenuOpen(dd.classList.contains('hidden'));
    });
    $('#menuAdminBtn').addEventListener('click', () => {
      setMenuOpen(false);
      switchTab('admin');
    });
    document.addEventListener('click', (e) => {
      const wrap = $('#menuWrap');
      if (wrap && !wrap.contains(e.target)) setMenuOpen(false);
    });
    document.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') setMenuOpen(false);
    });

    try {
      const status = await api('/api/auth/status');
      state.version = status.version || '1.0.0';
      state.maxUsers = status.max_users || 5;
      if (status.needs_setup) {
        showAuthScreen(true);
      } else if (!status.user) {
        showAuthScreen(false);
      } else {
        state.user = status.user;
        await enterApp();
      }
    } catch (err) {
      showAuthScreen(false, err.message);
    }
  }

  function showAuthScreen(needsSetup, errMsg = '') {
    closeStreams();
    stopWatchProgressTimer();
    $('#appShell').classList.add('hidden');
    $('#authScreen').classList.remove('hidden');
    $('#setupForm').classList.toggle('hidden', !needsSetup);
    $('#loginForm').classList.toggle('hidden', needsSetup);
    $('#authSubtitle').textContent = needsSetup
      ? 'Set up your initial Admin account'
      : 'Sign in with your username and password';
    setAuthError(errMsg);
  }

  function setAuthError(msg) {
    const box = $('#authError');
    if (!msg) {
      box.classList.add('hidden');
      box.textContent = '';
    } else {
      box.textContent = msg;
      box.classList.remove('hidden');
    }
  }

  async function handleSetupSubmit(e) {
    e.preventDefault();
    setAuthError('');
    const username = $('#setupUser').value.trim();
    const display_name = $('#setupDisplay').value.trim() || username;
    const password = $('#setupPass').value;
    const password2 = $('#setupPass2').value;
    if (password !== password2) {
      setAuthError('Passwords do not match.');
      return;
    }
    try {
      const res = await api('/api/auth/setup', { method: 'POST', body: { username, display_name, password } });
      state.user = res.user;
      toast('Admin account created!');
      await enterApp();
    } catch (err) {
      setAuthError(err.message);
    }
  }

  async function handleLoginSubmit(e) {
    e.preventDefault();
    setAuthError('');
    try {
      const res = await api('/api/auth/login', {
        method: 'POST',
        body: { username: $('#loginUser').value.trim(), password: $('#loginPass').value },
      });
      state.user = res.user;
      $('#loginPass').value = '';
      await enterApp();
    } catch (err) {
      setAuthError(err.message);
    }
  }

  async function handleLogout() {
    setMenuOpen(false);
    try { await api('/api/auth/logout', { method: 'POST' }); } catch (_) {}
    state.user = null;
    state.chatMessages = [];
    state.chatLoaded = false;
    state.chatUnread = 0;
    showAuthScreen(false);
  }

  async function enterApp() {
    $('#authScreen').classList.add('hidden');
    $('#appShell').classList.remove('hidden');
    await refreshBootstrap();

    $('#userLabel').textContent = state.user.display_name || state.user.username;
    const av = $('#userAvatar');
    av.textContent = initialLetter(state.user.display_name || state.user.username);
    av.classList.toggle('admin-avatar', isAdmin());
    $('#userRolePill').classList.toggle('hidden', !isAdmin());
    for (const el of document.querySelectorAll('.admin-only')) {
      el.classList.toggle('hidden', !isAdmin());
    }

    connectChatSSE();
    if (isAdmin()) connectScanSSE();

    // If admin and zero roots configured yet, nudge directly to Admin tab; else Courses.
    if (isAdmin() && state.roots.length === 0) {
      switchTab('admin');
    } else {
      switchTab('courses');
    }
  }

  async function refreshBootstrap() {
    const data = await api('/api/bootstrap');
    state.user = data.user;
    state.stats = data.stats || {};
    state.roots = data.roots || [];
    state.tags = data.tags || [];
    state.scanStatus = data.scan_status || state.scanStatus;
    state.chatStats = data.chat_stats || {};
    renderScanBanner();
  }

  function closeStreams() {
    if (state.chatES) { state.chatES.close(); state.chatES = null; }
    if (state.scanES) { state.scanES.close(); state.scanES = null; }
  }

  function connectScanSSE() {
    if (state.scanES) state.scanES.close();
    const es = new EventSource('/api/admin/scan/events');
    es.onmessage = (ev) => {
      try {
        const prevRunning = state.scanStatus.running;
        state.scanStatus = JSON.parse(ev.data);
        renderScanBanner();
        if (prevRunning && !state.scanStatus.running) {
          toast(state.scanStatus.message || 'Background job finished');
          refreshBootstrap().then(() => {
            if (state.activeTab === 'courses') renderCoursesTab();
            else if (state.activeTab === 'videos') renderVideosTab();
            else if (state.activeTab === 'admin') renderAdminTab();
          });
        }
      } catch (_) {}
    };
    state.scanES = es;
  }

  function renderScanBanner() {
    const banner = $('#scanBanner');
    if (!isAdmin() || !state.scanStatus || !state.scanStatus.running) {
      banner.classList.add('hidden');
      return;
    }
    banner.classList.remove('hidden');
    $('#scanBannerText').textContent = state.scanStatus.message || 'Scanning...';
    const pct = state.scanStatus.total > 0
      ? Math.min(100, Math.round((state.scanStatus.processed / state.scanStatus.total) * 100))
      : 15;
    $('#scanBannerFill').style.width = `${pct}%`;
  }

  function connectChatSSE() {
    if (state.chatES) state.chatES.close();
    const es = new EventSource('/api/chat/events');
    es.onmessage = (ev) => {
      try {
        const data = JSON.parse(ev.data);
        if (data.type === 'message' && data.message) {
          if (!state.chatMessages.some((m) => m.id === data.message.id)) {
            state.chatMessages.push(data.message);
          }
          if (state.activeTab === 'chat') {
            appendChatMessageDOM(data.message);
          } else if (data.message.user_id !== state.user.id) {
            state.chatUnread++;
            updateChatBadge();
          }
        } else if (data.type === 'delete' && data.message_id) {
          state.chatMessages = state.chatMessages.filter((m) => m.id !== data.message_id);
          if (state.activeTab === 'chat') renderChatMessagesList();
        } else if (data.type === 'flush') {
          state.chatLoaded = false;
          state.chatMessages = [];
          if (state.activeTab === 'chat') loadAndRenderChat();
        }
      } catch (_) {}
    };
    state.chatES = es;
  }

  function updateChatBadge() {
    const badge = $('#chatUnreadBadge');
    if (state.chatUnread > 0) {
      badge.textContent = state.chatUnread > 99 ? '99+' : String(state.chatUnread);
      badge.classList.remove('hidden');
    } else {
      badge.classList.add('hidden');
    }
  }

  // --- Navigation ---
  function switchTab(tab) {
    setMenuOpen(false);
    stopWatchProgressTimer();
    state.activeTab = tab;
    for (const btn of document.querySelectorAll('.nav-tab')) {
      btn.classList.toggle('active', btn.dataset.tab === tab);
    }
    const adminMenuBtn = $('#menuAdminBtn');
    if (adminMenuBtn) adminMenuBtn.classList.toggle('active', tab === 'admin');
    if (tab === 'chat') {
      state.chatUnread = 0;
      updateChatBadge();
      renderChatTab();
    } else if (tab === 'courses') {
      renderCoursesTab();
    } else if (tab === 'videos') {
      renderVideosTab();
    } else if (tab === 'playlists') {
      renderPlaylistsTab();
    } else if (tab === 'admin' && isAdmin()) {
      renderAdminTab();
    }
  }

  // =========================================================================
  // COLLAPSIBLE + SEARCHABLE TAG BAR HELPER (Courses & Videos)
  // =========================================================================
  function renderCollapsibleTagBarHTML(prefix, filter, countField) {
    const tagById = new Map(state.tags.map((t) => [t.id, t]));
    const selectedTags = [...filter.tags].map((id) => tagById.get(id)).filter(Boolean);
    const hasActive = filter.untagged || selectedTags.length > 0;
    const qLower = (filter.tagQuery || '').toLowerCase().trim();

    return `
      <div class="tag-filter-wrap" id="${prefix}TagWrap">
        <div class="tag-filter-head">
          <button type="button" class="btn btn-xs ${filter.tagsOpen || selectedTags.length ? 'btn-primary' : ''}" id="${prefix}ToggleTagsBtn">
            🏷 Tags (${state.tags.length}) ${filter.tagsOpen ? '▴' : '▾'}
          </button>
          <button type="button" class="tag-chip ${filter.untagged ? 'active' : ''}" id="${prefix}UntaggedBtn">Untagged Only</button>
          ${selectedTags.map((t) => `
            <button type="button" class="tag-chip active" data-rm-active-tag="${t.id}" title="Remove tag filter">
              ${esc(t.name)} ✕
            </button>`).join('')}
          ${hasActive ? `<button type="button" class="btn btn-xs btn-ghost" id="${prefix}ClearTagsBtn">Clear</button>` : ''}
        </div>
        <div class="tag-drawer ${filter.tagsOpen ? '' : 'hidden'}" id="${prefix}TagDrawer">
          <input type="search" id="${prefix}TagSearchIn" placeholder="Search ${state.tags.length} tags..." value="${esc(filter.tagQuery || '')}">
          <div class="tag-drawer-grid" id="${prefix}TagGrid">
            ${state.tags.length === 0 ? `<span class="muted small">No tags created yet.</span>` : state.tags.map((t) => {
              const hidden = qLower && !t.name.toLowerCase().includes(qLower) ? 'hidden' : '';
              return `<button type="button" class="tag-chip ${filter.tags.has(t.id) ? 'active' : ''} ${hidden}" data-tag-id="${t.id}" data-tag-name="${esc(t.name.toLowerCase())}">${esc(t.name)} <span class="muted">(${t[countField] || 0})</span></button>`;
            }).join('')}
          </div>
        </div>
      </div>`;
  }

  function wireCollapsibleTagBar(main, prefix, filter, onChange) {
    const toggleBtn = $(`#${prefix}ToggleTagsBtn`, main);
    const drawer = $(`#${prefix}TagDrawer`, main);
    const searchIn = $(`#${prefix}TagSearchIn`, main);
    const grid = $(`#${prefix}TagGrid`, main);

    if (toggleBtn && drawer) {
      toggleBtn.addEventListener('click', () => {
        filter.tagsOpen = !filter.tagsOpen;
        drawer.classList.toggle('hidden', !filter.tagsOpen);
        toggleBtn.innerHTML = `🏷 Tags (${state.tags.length}) ${filter.tagsOpen ? '▴' : '▾'}`;
        if (filter.tagsOpen && searchIn) searchIn.focus();
      });
    }
    if (searchIn && grid) {
      searchIn.addEventListener('input', (e) => {
        filter.tagQuery = e.target.value;
        const q = filter.tagQuery.toLowerCase().trim();
        for (const chip of grid.querySelectorAll('.tag-chip')) {
          chip.classList.toggle('hidden', q !== '' && !chip.dataset.tagName.includes(q));
        }
      });
    }
    const untaggedBtn = $(`#${prefix}UntaggedBtn`, main);
    if (untaggedBtn) {
      untaggedBtn.addEventListener('click', () => {
        filter.untagged = !filter.untagged;
        if (filter.untagged) filter.tags.clear();
        onChange();
      });
    }
    for (const chip of main.querySelectorAll(`#${prefix}TagGrid .tag-chip`)) {
      chip.addEventListener('click', () => {
        const id = Number(chip.dataset.tagId);
        filter.untagged = false;
        if (filter.tags.has(id)) filter.tags.delete(id);
        else filter.tags.add(id);
        onChange();
      });
    }
    for (const rm of main.querySelectorAll(`#${prefix}TagWrap [data-rm-active-tag]`)) {
      rm.addEventListener('click', () => {
        filter.tags.delete(Number(rm.dataset.rmActiveTag));
        onChange();
      });
    }
    const clearBtn = $(`#${prefix}ClearTagsBtn`, main);
    if (clearBtn) {
      clearBtn.addEventListener('click', () => {
        filter.tags.clear();
        filter.untagged = false;
        onChange();
      });
    }
  }

  // =========================================================================
  // COURSES TAB
  // =========================================================================
  async function renderCoursesTab() {
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading courses...</div>`;

    const params = new URLSearchParams();
    if (state.courseFilter.q) params.set('q', state.courseFilter.q);
    if (state.courseFilter.rootId) params.set('root_id', state.courseFilter.rootId);
    if (state.courseFilter.untagged) params.set('untagged', '1');
    else if (state.courseFilter.tags.size) params.set('tags', [...state.courseFilter.tags].join(','));
    params.set('sort', state.courseFilter.sort);

    try {
      const [cRes, contRes] = await Promise.all([
        api('/api/courses?' + params.toString()),
        api('/api/videos?watched=in_progress&sort=watched_recent&limit=6'),
      ]);
      const courses = cRes.courses || [];
      const cont = contRes.videos || [];

      let html = '';

      if (cont.length > 0 && !state.courseFilter.q && !state.courseFilter.untagged && state.courseFilter.tags.size === 0) {
        html += `
          <div class="panel">
            <div class="row" style="margin-bottom:10px;">
              <strong>Continue Watching</strong>
              <span class="muted small">Pick up where you left off</span>
            </div>
            <div class="card-grid">
              ${cont.map((v) => renderVideoCardHTML(v, false, true)).join('')}
            </div>
          </div>`;
      }

      html += `
        <div class="toolbar">
          <input type="search" id="courseSearchInput" placeholder="Search courses or tags..." value="${esc(state.courseFilter.q)}">
          <select id="courseRootSelect">
            <option value="">All Directories</option>
            ${state.roots.map((r) => `<option value="${r.id}" ${String(r.id) === String(state.courseFilter.rootId) ? 'selected' : ''}>${esc(r.label)}</option>`).join('')}
          </select>
          <select id="courseSortSelect">
            <option value="name" ${state.courseFilter.sort === 'name' ? 'selected' : ''}>Sort: Name</option>
            <option value="videos" ${state.courseFilter.sort === 'videos' ? 'selected' : ''}>Sort: Most Videos</option>
            <option value="duration" ${state.courseFilter.sort === 'duration' ? 'selected' : ''}>Sort: Duration</option>
            <option value="recent" ${state.courseFilter.sort === 'recent' ? 'selected' : ''}>Sort: Recently Added</option>
          </select>
          <span class="muted small">${courses.length} course${courses.length === 1 ? '' : 's'}</span>
        </div>`;

      html += renderCollapsibleTagBarHTML('course', state.courseFilter, 'course_count');

      if (isAdmin() && state.selectedCourses.size > 0) {
        html += `
          <div class="bulk-bar">
            <strong>${state.selectedCourses.size} course(s) selected</strong>
            <button class="btn btn-sm btn-primary" id="bulkTagCoursesBtn">Add / Remove Tags</button>
            <button class="btn btn-sm btn-ghost" id="clearCourseSelBtn">Clear Selection</button>
          </div>`;
      }

      if (courses.length === 0) {
        html += `<div class="panel muted">No courses found.${isAdmin() ? ' Add and scan a directory in the <strong>Admin</strong> tab.' : ''}</div>`;
      } else {
        html += `<div class="card-grid">${courses.map((c) => renderCourseCardHTML(c)).join('')}</div>`;
      }

      main.innerHTML = html;

      // Wire events
      let debounce = null;
      $('#courseSearchInput').addEventListener('input', (e) => {
        clearTimeout(debounce);
        debounce = setTimeout(() => {
          state.courseFilter.q = e.target.value.trim();
          renderCoursesTab();
        }, 250);
      });
      $('#courseRootSelect').addEventListener('change', (e) => {
        state.courseFilter.rootId = e.target.value;
        renderCoursesTab();
      });
      $('#courseSortSelect').addEventListener('change', (e) => {
        state.courseFilter.sort = e.target.value;
        renderCoursesTab();
      });
      wireCollapsibleTagBar(main, 'course', state.courseFilter, renderCoursesTab);

      for (const el of main.querySelectorAll('[data-open-course]')) {
        el.addEventListener('click', () => openCourseDetail(Number(el.dataset.openCourse)));
      }
      for (const el of main.querySelectorAll('[data-play-video]')) {
        el.addEventListener('click', () => openVideoPlayer(Number(el.dataset.playVideo)));
      }
      for (const el of main.querySelectorAll('[data-add-pl-video]')) {
        el.addEventListener('click', (e) => { e.stopPropagation(); openAddToPlaylistModal(Number(el.dataset.addPlVideo)); });
      }
      for (const el of main.querySelectorAll('[data-rm-continue-video]')) {
        el.addEventListener('click', async (e) => {
          e.stopPropagation();
          try {
            await api(`/api/videos/${el.dataset.rmContinueVideo}/progress`, { method: 'DELETE' });
            toast('Removed from Continue Watching');
            renderCoursesTab();
          } catch (err) { toast(err.message, true); }
        });
      }
      for (const chk of main.querySelectorAll('.course-sel-chk')) {
        chk.addEventListener('change', (e) => {
          const id = Number(e.target.dataset.id);
          if (e.target.checked) state.selectedCourses.add(id);
          else state.selectedCourses.delete(id);
          renderCoursesTab();
        });
      }
      const bulkBtn = $('#bulkTagCoursesBtn');
      if (bulkBtn) bulkBtn.addEventListener('click', () => openBulkTagModal('courses', [...state.selectedCourses], () => { state.selectedCourses.clear(); renderCoursesTab(); }));
      const clearSel = $('#clearCourseSelBtn');
      if (clearSel) clearSel.addEventListener('click', () => { state.selectedCourses.clear(); renderCoursesTab(); });
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderCourseCardHTML(c) {
    const pct = c.video_count > 0 ? Math.round((c.completed_count / c.video_count) * 100) : 0;
    const isDocsOnly = c.video_count === 0;
    const thumb = c.cover_video_id
      ? `<img loading="lazy" src="/api/videos/${c.cover_video_id}/thumb" alt="" onerror="this.style.display='none'">`
      : `<div class="card-thumb-placeholder">${isDocsOnly ? '📄' : '📚'}</div>`;
    const checked = state.selectedCourses.has(c.id) ? 'checked' : '';
    return `
      <div class="card">
        <div class="card-thumb" data-open-course="${c.id}">
          ${thumb}
          <div class="thumb-badge-left">
            ${isDocsOnly ? `<span class="mini-badge docs-only">📄 Docs Only</span>` : `<span class="mini-badge">${c.video_count} videos</span>`}
            ${c.artifact_count > 0 ? `<span class="mini-badge">${c.artifact_count} files</span>` : ''}
          </div>
          ${c.total_duration_sec > 0 ? `<span class="thumb-badge">${fmtDur(c.total_duration_sec)}</span>` : ''}
          ${isAdmin() ? `<input type="checkbox" class="card-select-chk course-sel-chk" data-id="${c.id}" ${checked} onclick="event.stopPropagation()">` : ''}
          ${pct > 0 ? `<div class="progress-strip"><div style="width:${pct}%"></div></div>` : ''}
        </div>
        <div class="card-body">
          <div class="card-title" data-open-course="${c.id}" title="${esc(c.name)}">${esc(c.name)}</div>
          <div class="card-meta">
            <span>${esc(c.root_label || '')}</span>
            <span>${isDocsOnly ? `· ${c.artifact_count} file${c.artifact_count === 1 ? '' : 's'}` : `· ${c.completed_count}/${c.video_count} watched`}</span>
          </div>
          ${c.tags && c.tags.length ? `<div class="card-tags">${c.tags.map((t) => `<span class="tag-pill">${esc(t.name)}</span>`).join('')}</div>` : ''}
        </div>
      </div>`;
  }

  // =========================================================================
  // COURSE DETAIL VIEW
  // =========================================================================
  async function openCourseDetail(courseID) {
    stopWatchProgressTimer();
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading course...</div>`;
    try {
      const data = await api(`/api/courses/${courseID}`);
      const c = data.course;
      const videos = data.videos || [];
      const artifacts = data.artifacts || [];
      state.currentCourse = data;

      const pct = c.video_count > 0 ? Math.round((c.completed_count / c.video_count) * 100) : 0;

      // Group videos & artifacts by section_name preserving natural order
      const sectionOrder = [];
      const sectionMap = new Map();
      const ensureSec = (name) => {
        const key = name || 'General';
        if (!sectionMap.has(key)) {
          sectionMap.set(key, { name: key, videos: [], artifacts: [] });
          sectionOrder.push(key);
        }
        return sectionMap.get(key);
      };
      for (const v of videos) ensureSec(v.section_name).videos.push(v);
      for (const a of artifacts) ensureSec(a.section_name).artifacts.push(a);

      // Find best resume video (first unwatched or first video)
      const resumeVid = videos.find((v) => !v.completed && v.progress_sec > 2)
        || videos.find((v) => !v.completed)
        || videos[0];

      let html = `
        <div class="panel">
          <div class="row" style="margin-bottom:10px;">
            <button class="btn btn-sm" id="backCoursesBtn">← Courses</button>
            <span class="muted small">${esc(c.root_label)}</span>
            <span class="spacer"></span>
            <button class="btn btn-sm" id="shareCourseChatBtn">Share to Chat</button>
            ${isAdmin() ? `<button class="btn btn-sm" id="editCourseTagsBtn">Edit Tags</button>` : ''}
            ${isAdmin() ? `<button class="btn btn-sm btn-danger" id="demoteCourseBtn">Move to Uncategorised</button>` : ''}
          </div>
          <h2 style="margin:0 0 8px 0;">${esc(c.name)}</h2>
          <div class="row muted small" style="margin-bottom:10px;">
            <span>${c.video_count} lectures</span>
            ${c.artifact_count > 0 ? `<span>· ${c.artifact_count} companion files</span>` : ''}
            ${c.total_duration_sec > 0 ? `<span>· ${fmtDur(c.total_duration_sec)} total</span>` : ''}
            <span>· ${c.completed_count}/${c.video_count} completed (${pct}%)</span>
          </div>
          <div class="course-progress-bar" style="margin-bottom:12px;"><div style="width:${pct}%"></div></div>
          <div class="row">
            ${resumeVid ? `<button class="btn btn-primary" id="playCourseResumeBtn">▶ ${resumeVid.progress_sec > 2 ? 'Continue Course' : 'Start Course'}</button>` : ''}
            <div class="card-tags">
              ${(c.tags || []).map((t) => `<span class="tag-pill">${esc(t.name)}</span>`).join('')}
            </div>
          </div>
        </div>
        <div id="inlineAudioHost"></div>`;

      for (let idx = 0; idx < sectionOrder.length; idx++) {
        const sec = sectionMap.get(sectionOrder[idx]);
        html += `
          <div class="section-block">
            <div class="section-header" data-toggle-sec="${idx}">
              <span>▾ ${esc(sec.name)}</span>
              <span class="muted small">${sec.videos.length} video${sec.videos.length === 1 ? '' : 's'}${sec.artifacts.length ? ` · ${sec.artifacts.length} file${sec.artifacts.length === 1 ? '' : 's'}` : ''}</span>
            </div>
            <div class="section-items" id="secItems-${idx}">
              ${sec.videos.map((v) => {
                const vPct = v.duration_sec > 0 ? Math.min(100, Math.round((v.progress_sec / v.duration_sec) * 100)) : 0;
                return `
                  <div class="lecture-row">
                    <button class="btn btn-xs ${v.completed ? 'btn-primary' : ''}" data-toggle-watched="${v.id}" data-done="${v.completed ? '1' : '0'}" title="Toggle watched">${v.completed ? '✓' : '○'}</button>
                    <div class="lecture-title" data-play-course-vid="${v.id}">
                      ${esc(v.title)}
                      ${v.progress_sec > 2 && !v.completed ? `<span class="muted small"> (${fmtDur(v.progress_sec)} · ${vPct}%)</span>` : ''}
                    </div>
                    ${v.subtitle_count > 0 ? `<span class="tag-pill">CC</span>` : ''}
                    <span class="muted small mono">${v.duration_sec > 0 ? fmtDur(v.duration_sec) : ''}</span>
                    <button class="btn btn-xs" data-add-pl-video="${v.id}" title="Add to playlist">+ Playlist</button>
                    <button class="btn btn-xs btn-primary" data-play-course-vid="${v.id}">▶</button>
                  </div>`;
              }).join('')}
              ${sec.artifacts.map((a) => renderArtifactRowHTML(a)).join('')}
            </div>
          </div>`;
      }

      main.innerHTML = html;

      $('#backCoursesBtn').addEventListener('click', () => switchTab('courses'));
      if (resumeVid) {
        $('#playCourseResumeBtn').addEventListener('click', () => openVideoPlayer(resumeVid.id, videos, c.name, artifacts));
      }
      $('#shareCourseChatBtn').addEventListener('click', () => openShareToChatModal('course', c.id, c.name));
      if (isAdmin()) {
        $('#editCourseTagsBtn').addEventListener('click', () => openSingleTagModal('course', c.id, c.tags || [], () => openCourseDetail(c.id)));
        $('#demoteCourseBtn').addEventListener('click', async () => {
          if (!confirm(`Move "${c.name}" to Uncategorised? Files on disk are untouched.`)) return;
          try {
            await api('/api/admin/folders/mode', {
              method: 'POST',
              body: { root_id: c.root_id, folder_rel_path: c.rel_path, mode: 'uncategorised' },
            });
            toast('Moved to Uncategorised');
            await refreshBootstrap();
            switchTab('courses');
          } catch (err) { toast(err.message, true); }
        });
      }

      for (const hdr of main.querySelectorAll('[data-toggle-sec]')) {
        hdr.addEventListener('click', () => {
          const box = $(`#secItems-${hdr.dataset.toggleSec}`);
          box.classList.toggle('hidden');
        });
      }
      for (const el of main.querySelectorAll('[data-play-course-vid]')) {
        el.addEventListener('click', () => {
          const vidId = Number(el.dataset.playCourseVid);
          const vObj = videos.find((x) => x.id === vidId);
          const secArts = artifacts.filter((a) => !vObj || a.section_name === vObj.section_name);
          openVideoPlayer(vidId, videos, c.name, secArts);
        });
      }
      for (const el of main.querySelectorAll('[data-toggle-watched]')) {
        el.addEventListener('click', async () => {
          const vidId = Number(el.dataset.toggleWatched);
          const nextDone = el.dataset.done !== '1';
          try {
            await api(`/api/videos/${vidId}/progress`, { method: 'POST', body: { position_sec: 0, duration_sec: 0, completed: nextDone } });
            openCourseDetail(c.id);
          } catch (err) { toast(err.message, true); }
        });
      }
      for (const el of main.querySelectorAll('[data-add-pl-video]')) {
        el.addEventListener('click', () => openAddToPlaylistModal(Number(el.dataset.addPlVideo)));
      }
      wireInlineAudioButtons(main);
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderArtifactRowHTML(a) {
    return `
      <div class="artifact-row">
        <span class="artifact-kind">${esc(a.kind)}</span>
        <span style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;">${esc(a.filename)}</span>
        <span class="muted small">${fmtBytes(a.size_bytes)}</span>
        ${a.kind === 'pdf' ? `<a class="btn btn-xs" href="/api/artifacts/${a.id}/view" target="_blank" rel="noopener">Open PDF</a>` : ''}
        ${a.kind === 'audio' ? `<button class="btn btn-xs" data-play-audio-id="${a.id}" data-play-audio-name="${esc(a.filename)}">▶ Play Audio</button>` : ''}
        <a class="btn btn-xs" href="/api/artifacts/${a.id}/download">Download</a>
      </div>`;
  }

  function wireInlineAudioButtons(container) {
    for (const btn of container.querySelectorAll('[data-play-audio-id]')) {
      btn.addEventListener('click', () => {
        const id = btn.dataset.playAudioId;
        const name = btn.dataset.playAudioName;
        const host = $('#inlineAudioHost');
        if (!host) return;
        host.innerHTML = `
          <div class="panel audio-drawer" style="margin-bottom:14px;">
            <strong class="small">🎵 ${esc(name)}</strong>
            <audio controls autoplay src="/api/artifacts/${id}/view"></audio>
            <button class="btn btn-xs btn-ghost" id="closeAudioDrawerBtn">✕</button>
          </div>`;
        $('#closeAudioDrawerBtn').addEventListener('click', () => { host.innerHTML = ''; });
      });
    }
  }

  // =========================================================================
  // VIDEOS / UNCATEGORISED TAB
  // =========================================================================
  async function renderVideosTab() {
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading videos...</div>`;

    const f = state.videoFilter;
    const params = new URLSearchParams();
    if (f.q) params.set('q', f.q);
    if (f.rootId) params.set('root_id', f.rootId);
    if (f.uncategorised) params.set('uncategorised', '1');
    if (f.untagged) params.set('untagged', '1');
    else if (f.tags.size) params.set('tags', [...f.tags].join(','));
    if (f.subtitles) params.set('subtitles', '1');
    if (f.watched) params.set('watched', f.watched);
    params.set('sort', f.sort);
    params.set('limit', String(f.limit));
    params.set('offset', String(f.offset));

    try {
      const [vRes, artRes] = await Promise.all([
        api('/api/videos?' + params.toString()),
        f.uncategorised ? api(`/api/artifacts?root_id=${encodeURIComponent(f.rootId)}&q=${encodeURIComponent(f.q)}`) : Promise.resolve({ artifacts: [] }),
      ]);
      const videos = vRes.videos || [];
      const total = vRes.total || 0;
      const uncatArts = artRes.artifacts || [];

      let html = `
        <div class="toolbar">
          <input type="search" id="vidSearchInput" placeholder="Search videos, courses, tags..." value="${esc(f.q)}">
          <select id="vidScopeSelect">
            <option value="all" ${!f.uncategorised ? 'selected' : ''}>All Videos</option>
            <option value="uncat" ${f.uncategorised ? 'selected' : ''}>Uncategorised Only</option>
          </select>
          <select id="vidRootSelect">
            <option value="">All Directories</option>
            ${state.roots.map((r) => `<option value="${r.id}" ${String(r.id) === String(f.rootId) ? 'selected' : ''}>${esc(r.label)}</option>`).join('')}
          </select>
          <select id="vidWatchedSelect">
            <option value="" ${f.watched === '' ? 'selected' : ''}>All Progress</option>
            <option value="unwatched" ${f.watched === 'unwatched' ? 'selected' : ''}>Unwatched</option>
            <option value="in_progress" ${f.watched === 'in_progress' ? 'selected' : ''}>In Progress</option>
            <option value="watched" ${f.watched === 'watched' ? 'selected' : ''}>Watched</option>
          </select>
          <select id="vidSortSelect">
            <option value="course" ${f.sort === 'course' ? 'selected' : ''}>Sort: Natural</option>
            <option value="name" ${f.sort === 'name' ? 'selected' : ''}>Sort: Name</option>
            <option value="recent" ${f.sort === 'recent' ? 'selected' : ''}>Sort: Recent</option>
            <option value="duration" ${f.sort === 'duration' ? 'selected' : ''}>Sort: Duration</option>
            <option value="size" ${f.sort === 'size' ? 'selected' : ''}>Sort: Size</option>
          </select>
          <label class="row small" style="flex-direction:row;gap:5px;cursor:pointer;">
            <input type="checkbox" id="vidSubsOnly" ${f.subtitles ? 'checked' : ''}> CC Only
          </label>
          <button class="btn btn-sm" id="vidViewToggle">${f.view === 'grid' ? '☰ List' : '⊞ Grid'}</button>
          <span class="muted small">${total} video${total === 1 ? '' : 's'}</span>
        </div>`;

      html += renderCollapsibleTagBarHTML('vid', f, 'video_count');

      if (isAdmin()) {
        html += `
          <div class="bulk-bar ${state.selectedVideos.size === 0 ? 'hidden' : ''}" id="vidBulkBar">
            <strong>${state.selectedVideos.size} video(s) selected</strong>
            <button class="btn btn-sm btn-primary" id="bulkTagVidsBtn">Add / Remove Tags</button>
            <button class="btn btn-sm" id="selAllVisibleVidsBtn">Select All (${videos.length})</button>
            <button class="btn btn-sm btn-ghost" id="clearVidSelBtn">Clear Selection</button>
          </div>`;
      }

      if (videos.length === 0) {
        html += `<div class="panel muted">No matching videos found.</div>`;
      } else if (f.view === 'grid') {
        html += `<div class="card-grid">${videos.map((v) => renderVideoCardHTML(v, isAdmin())).join('')}</div>`;
      } else {
        html += `<div>${videos.map((v) => renderVideoListRowHTML(v, isAdmin())).join('')}</div>`;
      }

      // Pagination
      if (total > f.limit) {
        const page = Math.floor(f.offset / f.limit) + 1;
        const pages = Math.ceil(total / f.limit);
        html += `
          <div class="row" style="justify-content:center;margin-top:16px;">
            <button class="btn btn-sm" id="vidPrevPage" ${f.offset <= 0 ? 'disabled' : ''}>← Previous</button>
            <span class="muted small">Page ${page} of ${pages}</span>
            <button class="btn btn-sm" id="vidNextPage" ${f.offset + f.limit >= total ? 'disabled' : ''}>Next →</button>
          </div>`;
      }

      if (f.uncategorised && uncatArts.length > 0) {
        html += `
          <div id="inlineAudioHost" style="margin-top:16px;"></div>
          <div class="section-block" style="margin-top:16px;">
            <div class="section-header"><span>Uncategorised Companion Files &amp; Audio (${uncatArts.length})</span></div>
            <div class="section-items">${uncatArts.map((a) => renderArtifactRowHTML(a)).join('')}</div>
          </div>`;
      }

      main.innerHTML = html;

      let debounce = null;
      $('#vidSearchInput').addEventListener('input', (e) => {
        clearTimeout(debounce);
        debounce = setTimeout(() => { f.q = e.target.value.trim(); f.offset = 0; renderVideosTab(); }, 250);
      });
      $('#vidScopeSelect').addEventListener('change', (e) => { f.uncategorised = e.target.value === 'uncat'; f.offset = 0; renderVideosTab(); });
      $('#vidRootSelect').addEventListener('change', (e) => { f.rootId = e.target.value; f.offset = 0; renderVideosTab(); });
      $('#vidWatchedSelect').addEventListener('change', (e) => { f.watched = e.target.value; f.offset = 0; renderVideosTab(); });
      $('#vidSortSelect').addEventListener('change', (e) => { f.sort = e.target.value; f.offset = 0; renderVideosTab(); });
      $('#vidSubsOnly').addEventListener('change', (e) => { f.subtitles = e.target.checked; f.offset = 0; renderVideosTab(); });
      $('#vidViewToggle').addEventListener('click', () => { f.view = f.view === 'grid' ? 'list' : 'grid'; renderVideosTab(); });

      wireCollapsibleTagBar(main, 'vid', f, () => { f.offset = 0; renderVideosTab(); });

      for (const el of main.querySelectorAll('[data-play-video]')) {
        el.addEventListener('click', () => openVideoPlayer(Number(el.dataset.playVideo), videos, f.uncategorised ? 'Uncategorised' : 'Library Videos'));
      }
      for (const el of main.querySelectorAll('[data-add-pl-video]')) {
        el.addEventListener('click', (e) => { e.stopPropagation(); openAddToPlaylistModal(Number(el.dataset.addPlVideo)); });
      }
      for (const el of main.querySelectorAll('[data-rm-continue-video]')) {
        el.addEventListener('click', async (e) => {
          e.stopPropagation();
          try {
            await api(`/api/videos/${el.dataset.rmContinueVideo}/progress`, { method: 'DELETE' });
            toast('Removed from Continue Watching');
            renderCoursesTab();
          } catch (err) { toast(err.message, true); }
        });
      }
      for (const el of main.querySelectorAll('[data-tag-video]')) {
        el.addEventListener('click', (e) => {
          e.stopPropagation();
          const v = videos.find((x) => x.id === Number(el.dataset.tagVideo));
          if (v) openSingleTagModal('video', v.id, v.tags || [], () => renderVideosTab());
        });
      }
      for (const chk of main.querySelectorAll('.vid-sel-chk')) {
        chk.addEventListener('change', (e) => {
          const id = Number(e.target.dataset.id);
          if (e.target.checked) state.selectedVideos.add(id); else state.selectedVideos.delete(id);
          renderVideosTab();
        });
      }
      const bulkBtn = $('#bulkTagVidsBtn');
      if (bulkBtn) bulkBtn.addEventListener('click', () => openBulkTagModal('videos', [...state.selectedVideos], () => { state.selectedVideos.clear(); renderVideosTab(); }));
      const selAllBtn = $('#selAllVisibleVidsBtn');
      if (selAllBtn) selAllBtn.addEventListener('click', () => { videos.forEach((v) => state.selectedVideos.add(v.id)); renderVideosTab(); });
      const clrSelBtn = $('#clearVidSelBtn');
      if (clrSelBtn) clrSelBtn.addEventListener('click', () => { state.selectedVideos.clear(); renderVideosTab(); });

      const prevP = $('#vidPrevPage');
      if (prevP) prevP.addEventListener('click', () => { f.offset = Math.max(0, f.offset - f.limit); renderVideosTab(); });
      const nextP = $('#vidNextPage');
      if (nextP) nextP.addEventListener('click', () => { f.offset += f.limit; renderVideosTab(); });
      wireInlineAudioButtons(main);
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderVideoCardHTML(v, showSelect, showRemoveContinue = false) {
    const pct = v.duration_sec > 0 ? Math.min(100, Math.round((v.progress_sec / v.duration_sec) * 100)) : 0;
    const allTags = mergeTagArrays(v.tags, v.course_tags);
    const checked = state.selectedVideos.has(v.id) ? 'checked' : '';
    return `
      <div class="card">
        <div class="card-thumb" data-play-video="${v.id}">
          <img loading="lazy" src="/api/videos/${v.id}/thumb" alt="" onerror="this.style.display='none'">
          <div class="thumb-badge-left">
            ${v.completed ? `<span class="mini-badge watched">✓ Watched</span>` : ''}
            ${v.subtitle_count > 0 ? `<span class="mini-badge">CC</span>` : ''}
          </div>
          ${v.duration_sec > 0 ? `<span class="thumb-badge">${fmtDur(v.duration_sec)}</span>` : ''}
          ${showSelect ? `<input type="checkbox" class="card-select-chk vid-sel-chk" data-id="${v.id}" ${checked} onclick="event.stopPropagation()">` : ''}
          ${pct > 0 && !v.completed ? `<div class="progress-strip"><div style="width:${pct}%"></div></div>` : ''}
        </div>
        <div class="card-body">
          <div class="card-title" data-play-video="${v.id}" title="${esc(v.title)}">${esc(v.title)}</div>
          <div class="card-meta">
            <span>${esc(v.course_name || 'Uncategorised')}</span>
            ${v.height > 0 ? `<span>· ${v.height}p</span>` : ''}
          </div>
          ${allTags.length ? `<div class="card-tags">${allTags.map((t) => `<span class="tag-pill">${esc(t.name)}</span>`).join('')}</div>` : ''}
          <div class="card-actions">
            <button class="btn btn-xs btn-primary" data-play-video="${v.id}">▶ ${showRemoveContinue ? 'Resume' : 'Play'}</button>
            <button class="btn btn-xs" data-add-pl-video="${v.id}">+ Playlist</button>
            ${showRemoveContinue ? `<button class="btn btn-xs btn-ghost" data-rm-continue-video="${v.id}" title="Remove from Continue Watching">✕ Remove</button>` : ''}
            ${!showRemoveContinue && isAdmin() ? `<button class="btn btn-xs" data-tag-video="${v.id}">Tags</button>` : ''}
          </div>
        </div>
      </div>`;
  }

  function renderVideoListRowHTML(v, showSelect) {
    const allTags = mergeTagArrays(v.tags, v.course_tags);
    const checked = state.selectedVideos.has(v.id) ? 'checked' : '';
    return `
      <div class="list-table-row">
        ${showSelect ? `<input type="checkbox" class="vid-sel-chk" data-id="${v.id}" ${checked}>` : ''}
        <div class="list-thumb" data-play-video="${v.id}">
          <img loading="lazy" src="/api/videos/${v.id}/thumb" alt="" onerror="this.style.display='none'">
        </div>
        <div style="flex:1;min-width:0;">
          <div class="card-title" data-play-video="${v.id}">${esc(v.title)}</div>
          <div class="card-meta">
            <span>${esc(v.course_name || 'Uncategorised')}</span>
            ${v.section_name ? `<span>· ${esc(v.section_name)}</span>` : ''}
            <span>· ${fmtDur(v.duration_sec)}</span>
            ${v.subtitle_count > 0 ? `<span>· CC</span>` : ''}
            ${v.completed ? `<span style="color:var(--success)">· ✓ Watched</span>` : ''}
          </div>
          ${allTags.length ? `<div class="card-tags" style="margin-top:4px;">${allTags.map((t) => `<span class="tag-pill">${esc(t.name)}</span>`).join('')}</div>` : ''}
        </div>
        <div class="row">
          <button class="btn btn-xs" data-add-pl-video="${v.id}">+ Playlist</button>
          ${isAdmin() ? `<button class="btn btn-xs" data-tag-video="${v.id}">Tags</button>` : ''}
          <button class="btn btn-xs btn-primary" data-play-video="${v.id}">▶</button>
        </div>
      </div>`;
  }

  function mergeTagArrays(a, b) {
    const map = new Map();
    for (const t of (a || [])) map.set(t.id, t);
    for (const t of (b || [])) map.set(t.id, t);
    return [...map.values()];
  }

  // =========================================================================
  // WATCH / VIDEO PLAYER VIEW
  // =========================================================================
  function stopWatchProgressTimer() {
    if (state.watch.progressTimer) {
      clearInterval(state.watch.progressTimer);
      state.watch.progressTimer = null;
    }
  }

  async function openVideoPlayer(videoID, queue = null, queueTitle = '', sectionArtifacts = []) {
    stopWatchProgressTimer();
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading video...</div>`;
    try {
      const res = await api(`/api/videos/${videoID}`);
      const v = res.video;

      // If no queue passed and video belongs to a course, fetch the course queue + section artifacts automatically!
      if (!queue && v.course_id) {
        try {
          const cData = await api(`/api/courses/${v.course_id}`);
          queue = cData.videos || [v];
          queueTitle = cData.course.name;
          sectionArtifacts = (cData.artifacts || []).filter((a) => a.section_name === v.section_name);
        } catch (_) {
          queue = [v];
        }
      }
      if (!queue || queue.length === 0) queue = [v];
      const qIdx = queue.findIndex((x) => x.id === v.id);

      state.watch = {
        video: v,
        queue,
        queueIndex: qIdx,
        queueTitle: queueTitle || v.course_name || 'Queue',
        sectionArtifacts: sectionArtifacts || [],
        streamMode: v.playback_mode || 'direct',
        streamOffset: 0,
        autoNext: state.watch.autoNext,
        progressTimer: null,
        lastSavedSec: -1,
      };

      renderWatchView();
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderWatchView() {
    const w = state.watch;
    const v = w.video;
    const main = $('#mainContent');
    const isFFmpegMode = w.streamMode !== 'direct';
    const allTags = mergeTagArrays(v.tags, v.course_tags);

    let html = `
      <div class="row" style="margin-bottom:10px;">
        ${v.course_id
          ? `<button class="btn btn-sm" id="backToCourseBtn">← ${esc(v.course_name || 'Course')}</button>`
          : `<button class="btn btn-sm" id="backToVideosBtn">← Back to Videos</button>`}
        <span class="spacer"></span>
        <button class="btn btn-sm" id="watchAddPlBtn">+ Add to Playlist</button>
        <button class="btn btn-sm" id="watchShareChatBtn">Share to Chat</button>
        ${isAdmin() ? `<button class="btn btn-sm" id="watchEditTagsBtn">Edit Tags</button>` : ''}
      </div>

      <div class="watch-layout">
        <div>
          <div class="video-stage" id="videoStage">
            <video id="videoEl" controls playsinline crossorigin="anonymous">
              ${(v.subtitles || []).map((s, idx) =>
                `<track kind="subtitles" src="/api/subtitles/${s.id}.vtt" srclang="${esc(s.lang_code)}" label="${esc(s.label)} (${esc(s.format.toUpperCase())})" ${idx === 0 ? 'default' : ''}>`
              ).join('')}
            </video>
          </div>

          ${isFFmpegMode ? `
            <div class="ffmpeg-seek-row">
              <span class="small mono" id="ffTimeCur">${fmtDur(w.streamOffset)}</span>
              <input type="range" id="ffSeekSlider" min="0" max="${Math.max(1, Math.floor(v.duration_sec || 1))}" value="${Math.floor(w.streamOffset)}">
              <span class="small mono">${fmtDur(v.duration_sec)}</span>
              <span class="tag-pill">${esc(w.streamMode)}</span>
            </div>` : ''}

          <div class="player-controls-bar">
            <button class="btn btn-sm" id="skipBackBtn">↺ -10s</button>
            <button class="btn btn-sm" id="skipFwdBtn">+10s ↻</button>
            <select id="speedSelect" title="Playback speed">
              ${[0.5, 0.75, 1, 1.25, 1.5, 1.75, 2].map((sp) => `<option value="${sp}" ${sp === 1 ? 'selected' : ''}>${sp}x</option>`).join('')}
            </select>
            ${(v.subtitles || []).length > 0 ? `
              <select id="subTrackSelect" title="Subtitles">
                <option value="-1">Subtitles: Off</option>
                ${v.subtitles.map((s, idx) => `<option value="${idx}" ${idx === 0 ? 'selected' : ''}>CC: ${esc(s.label)}</option>`).join('')}
              </select>` : ''}
            <button class="btn btn-sm ${v.completed ? 'btn-primary' : ''}" id="watchDoneBtn">${v.completed ? '✓ Watched' : '○ Mark Watched'}</button>
            <label class="row small" style="flex-direction:row;gap:4px;cursor:pointer;margin-left:auto;">
              <input type="checkbox" id="autoNextChk" ${w.autoNext ? 'checked' : ''}> Auto-next
            </label>
            ${w.streamMode === 'direct' ? `<button class="btn btn-xs btn-ghost" id="forceTranscodeBtn" title="Switch to FFmpeg live stream if browser cannot decode audio/video">Fallback Stream</button>` : ''}
          </div>

          <div class="panel" style="margin-top:12px;">
            <h2 style="margin:0 0 6px 0;font-size:18px;">${esc(v.title)}</h2>
            <div class="row muted small" style="margin-bottom:8px;">
              ${v.course_name ? `<span>${esc(v.course_name)}</span>` : '<span>Uncategorised</span>'}
              ${v.section_name ? `<span>· ${esc(v.section_name)}</span>` : ''}
              ${v.duration_sec > 0 ? `<span>· ${fmtDur(v.duration_sec)}</span>` : ''}
              ${v.height > 0 ? `<span>· ${v.width}×${v.height}</span>` : ''}
              ${v.video_codec ? `<span>· ${esc(v.video_codec)}/${esc(v.audio_codec || 'none')}</span>` : ''}
              <span>· ${fmtBytes(v.size_bytes)}</span>
            </div>
            ${allTags.length ? `<div class="card-tags">${allTags.map((t) => `<span class="tag-pill">${esc(t.name)}</span>`).join('')}</div>` : ''}
          </div>

          <div id="inlineAudioHost"></div>
          ${w.sectionArtifacts.length > 0 ? `
            <div class="section-block">
              <div class="section-header"><span>Section Companion Files (${w.sectionArtifacts.length})</span></div>
              <div class="section-items">${w.sectionArtifacts.map((a) => renderArtifactRowHTML(a)).join('')}</div>
            </div>` : ''}
        </div>

        <aside class="queue-panel">
          <div class="queue-header">
            <span>${esc(w.queueTitle)} (${w.queue.length})</span>
            ${w.queueIndex >= 0 && w.queueIndex < w.queue.length - 1 ? `<button class="btn btn-xs btn-primary" id="nextInQueueBtn">Next →</button>` : ''}
          </div>
          <div class="queue-list" id="queueList">
            ${w.queue.map((qv, idx) => `
              <div class="queue-item ${qv.id === v.id ? 'current' : ''}" data-q-idx="${idx}">
                <span class="small muted">${qv.completed ? '✓' : (idx + 1)}</span>
                <div style="flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;">
                  <div>${esc(qv.title)}</div>
                  ${qv.section_name ? `<div class="muted small" style="font-size:11px;">${esc(qv.section_name)}</div>` : ''}
                </div>
                <span class="small muted mono">${qv.duration_sec > 0 ? fmtDur(qv.duration_sec) : ''}</span>
              </div>`).join('')}
          </div>
        </aside>
      </div>`;

    main.innerHTML = html;

    const vidEl = $('#videoEl');
    const savedSpeed = Number(localStorage.getItem('vidlibrary_speed') || '1');
    $('#speedSelect').value = String(savedSpeed);

    const startFrom = (!v.completed && v.progress_sec > 3 && (!v.duration_sec || v.progress_sec < v.duration_sec * 0.96))
      ? v.progress_sec
      : 0;

    function currentRealTime() {
      return w.streamMode === 'direct' ? (vidEl.currentTime || 0) : (w.streamOffset + (vidEl.currentTime || 0));
    }

    function loadStreamAt(offsetSec) {
      w.streamOffset = Math.max(0, offsetSec || 0);
      if (w.streamMode === 'direct') {
        vidEl.src = `/api/videos/${v.id}/stream`;
        vidEl.addEventListener('loadedmetadata', () => {
          vidEl.playbackRate = Number($('#speedSelect').value) || 1;
          if (w.streamOffset > 0 && isFinite(vidEl.duration) && w.streamOffset < vidEl.duration - 2) {
            vidEl.currentTime = w.streamOffset;
          }
          vidEl.play().catch(() => {});
        }, { once: true });
      } else {
        vidEl.src = `/api/videos/${v.id}/stream?mode=${encodeURIComponent(w.streamMode)}&start=${w.streamOffset.toFixed(2)}`;
        vidEl.addEventListener('loadedmetadata', () => {
          vidEl.playbackRate = Number($('#speedSelect').value) || 1;
          vidEl.play().catch(() => {});
        }, { once: true });
      }
    }

    loadStreamAt(startFrom);

    function seekRelative(delta) {
      const target = Math.max(0, currentRealTime() + delta);
      if (w.streamMode === 'direct') {
        vidEl.currentTime = Math.min(vidEl.duration || target, target);
      } else {
        loadStreamAt(target);
      }
    }

    // Touch double-tap left/right to rewind/forward 10s
    let lastTapTime = 0;
    vidEl.addEventListener('touchend', (e) => {
      const now = Date.now();
      if (now - lastTapTime < 300 && e.changedTouches.length === 1) {
        const rect = vidEl.getBoundingClientRect();
        const x = e.changedTouches[0].clientX - rect.left;
        if (x < rect.width * 0.35) { seekRelative(-10); toast('↺ -10s'); }
        else if (x > rect.width * 0.65) { seekRelative(10); toast('+10s ↻'); }
      }
      lastTapTime = now;
    });

    $('#skipBackBtn').addEventListener('click', () => seekRelative(-10));
    $('#skipFwdBtn').addEventListener('click', () => seekRelative(10));
    $('#speedSelect').addEventListener('change', (e) => {
      const sp = Number(e.target.value) || 1;
      vidEl.playbackRate = sp;
      localStorage.setItem('vidlibrary_speed', String(sp));
    });

    const subSel = $('#subTrackSelect');
    if (subSel) {
      const applySub = () => {
        const chosen = Number(subSel.value);
        for (let i = 0; i < vidEl.textTracks.length; i++) {
          vidEl.textTracks[i].mode = (i === chosen) ? 'showing' : 'disabled';
        }
      };
      subSel.addEventListener('change', applySub);
      vidEl.addEventListener('loadedmetadata', applySub, { once: true });
    }

    const ffSlider = $('#ffSeekSlider');
    if (ffSlider) {
      ffSlider.addEventListener('change', () => loadStreamAt(Number(ffSlider.value)));
      vidEl.addEventListener('timeupdate', () => {
        const cur = Math.floor(currentRealTime());
        const lbl = $('#ffTimeCur');
        if (lbl) lbl.textContent = fmtDur(cur);
        if (document.activeElement !== ffSlider) ffSlider.value = String(cur);
      });
    }

    const forceBtn = $('#forceTranscodeBtn');
    if (forceBtn) {
      forceBtn.addEventListener('click', () => {
        const cur = currentRealTime();
        w.streamMode = 'live';
        renderWatchView();
        setTimeout(() => {
          const sl = $('#ffSeekSlider');
          if (sl && cur > 1) { sl.value = String(Math.floor(cur)); sl.dispatchEvent(new Event('change')); }
        }, 50);
      });
    }

    async function saveProgress(forceCompleted = null) {
      const pos = currentRealTime();
      const dur = (w.streamMode === 'direct' && isFinite(vidEl.duration) && vidEl.duration > 0) ? vidEl.duration : (v.duration_sec || 0);
      if (forceCompleted === null && Math.abs(pos - w.lastSavedSec) < 2) return;
      w.lastSavedSec = pos;
      try {
        const body = { position_sec: pos, duration_sec: dur };
        if (forceCompleted !== null) body.completed = forceCompleted;
        const r = await api(`/api/videos/${v.id}/progress`, { method: 'POST', body });
        v.progress_sec = pos;
        v.completed = r.completed;
        const doneBtn = $('#watchDoneBtn');
        if (doneBtn) {
          doneBtn.textContent = v.completed ? '✓ Watched' : '○ Mark Watched';
          doneBtn.classList.toggle('btn-primary', v.completed);
        }
      } catch (_) {}
    }

    w.progressTimer = setInterval(() => {
      if (!vidEl.paused && !vidEl.ended) saveProgress(null);
    }, 5000);

    vidEl.addEventListener('pause', () => saveProgress(null));
    vidEl.addEventListener('ended', async () => {
      await saveProgress(true);
      if (w.autoNext && w.queueIndex >= 0 && w.queueIndex < w.queue.length - 1) {
        const nextV = w.queue[w.queueIndex + 1];
        openVideoPlayer(nextV.id, w.queue, w.queueTitle, w.sectionArtifacts);
      }
    });

    $('#watchDoneBtn').addEventListener('click', () => saveProgress(!v.completed));
    $('#autoNextChk').addEventListener('change', (e) => { w.autoNext = e.target.checked; });

    const backCourse = $('#backToCourseBtn');
    if (backCourse) backCourse.addEventListener('click', () => { saveProgress(null); openCourseDetail(v.course_id); });
    const backVids = $('#backToVideosBtn');
    if (backVids) backVids.addEventListener('click', () => { saveProgress(null); switchTab('videos'); });

    $('#watchAddPlBtn').addEventListener('click', () => openAddToPlaylistModal(v.id));
    $('#watchShareChatBtn').addEventListener('click', () => openShareToChatModal('video', v.id, v.course_name ? `${v.course_name} — ${v.title}` : v.title));
    if (isAdmin()) {
      $('#watchEditTagsBtn').addEventListener('click', () => openSingleTagModal('video', v.id, v.tags || [], () => openVideoPlayer(v.id, w.queue, w.queueTitle, w.sectionArtifacts)));
    }

    const nextBtn = $('#nextInQueueBtn');
    if (nextBtn) {
      nextBtn.addEventListener('click', () => {
        saveProgress(null);
        const nextV = w.queue[w.queueIndex + 1];
        openVideoPlayer(nextV.id, w.queue, w.queueTitle, w.sectionArtifacts);
      });
    }
    for (const qItem of main.querySelectorAll('.queue-item')) {
      qItem.addEventListener('click', () => {
        const idx = Number(qItem.dataset.qIdx);
        const targetV = w.queue[idx];
        if (targetV && targetV.id !== v.id) {
          saveProgress(null);
          openVideoPlayer(targetV.id, w.queue, w.queueTitle, w.sectionArtifacts);
        }
      });
    }
    wireInlineAudioButtons(main);
  }

  // =========================================================================
  // PLAYLISTS TAB
  // =========================================================================
  async function renderPlaylistsTab() {
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading playlists...</div>`;
    try {
      const res = await api('/api/playlists');
      state.playlists = res.playlists || [];
      const mine = state.playlists.filter((p) => p.can_edit);
      const shared = state.playlists.filter((p) => !p.can_edit);

      let html = `
        <div class="toolbar">
          <strong>Playlists</strong>
          <span class="spacer"></span>
          <button class="btn btn-primary btn-sm" id="newPlaylistBtn">+ New Playlist</button>
        </div>

        <h3 style="margin:6px 0 10px 0;">My Playlists (${mine.length})</h3>
        ${mine.length === 0
          ? `<div class="panel muted">You haven't created any playlists yet. Click <strong>+ New Playlist</strong> or use <strong>+ Playlist</strong> on any video.</div>`
          : `<div class="card-grid" style="margin-bottom:20px;">${mine.map(renderPlaylistCardHTML).join('')}</div>`}

        <h3 style="margin:14px 0 10px 0;">Shared by Others (${shared.length})</h3>
        ${shared.length === 0
          ? `<div class="panel muted">No shared playlists from other users yet.</div>`
          : `<div class="card-grid">${shared.map(renderPlaylistCardHTML).join('')}</div>`}`;

      main.innerHTML = html;
      $('#newPlaylistBtn').addEventListener('click', () => openPlaylistEditorModal(null, renderPlaylistsTab));
      for (const el of main.querySelectorAll('[data-open-pl]')) {
        el.addEventListener('click', () => openPlaylistDetail(Number(el.dataset.openPl)));
      }
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderPlaylistCardHTML(p) {
    const thumb = p.cover_video_id
      ? `<img loading="lazy" src="/api/videos/${p.cover_video_id}/thumb" alt="" onerror="this.style.display='none'">`
      : `<div class="card-thumb-placeholder">🎶</div>`;
    return `
      <div class="card">
        <div class="card-thumb" data-open-pl="${p.id}">
          ${thumb}
          <div class="thumb-badge-left">
            <span class="mini-badge">${p.item_count} videos</span>
            <span class="mini-badge">${p.is_public ? 'Shared' : 'Private'}</span>
          </div>
          ${p.total_duration_sec > 0 ? `<span class="thumb-badge">${fmtDur(p.total_duration_sec)}</span>` : ''}
        </div>
        <div class="card-body">
          <div class="card-title" data-open-pl="${p.id}">${esc(p.name)}</div>
          <div class="card-meta">
            <span>by ${esc(p.owner_name)}</span>
          </div>
          ${p.description ? `<div class="small muted">${esc(p.description)}</div>` : ''}
        </div>
      </div>`;
  }

  async function openPlaylistDetail(plID) {
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading playlist...</div>`;
    try {
      const data = await api(`/api/playlists/${plID}`);
      const p = data.playlist;
      const items = data.items || [];
      const queue = items.map((it) => it.video);

      let html = `
        <div class="panel">
          <div class="row" style="margin-bottom:8px;">
            <button class="btn btn-sm" id="backPlBtn">← Playlists</button>
            <span class="tag-pill">${p.is_public ? 'Shared with everyone' : 'Private'}</span>
            <span class="muted small">by ${esc(p.owner_name)}</span>
            <span class="spacer"></span>
            ${p.can_edit ? `<button class="btn btn-sm" id="editPlBtn">Edit / Share</button>` : ''}
            ${p.can_edit ? `<button class="btn btn-sm btn-danger" id="delPlBtn">Delete</button>` : ''}
          </div>
          <h2 style="margin:0 0 6px 0;">${esc(p.name)}</h2>
          ${p.description ? `<p class="muted" style="margin:0 0 10px 0;">${esc(p.description)}</p>` : ''}
          <div class="row">
            ${queue.length > 0 ? `<button class="btn btn-primary" id="playAllPlBtn">▶ Play All (${queue.length})</button>` : ''}
          </div>
        </div>`;

      if (items.length === 0) {
        html += `<div class="panel muted">This playlist is empty. Add videos using the <strong>+ Playlist</strong> button on any video or course lecture.</div>`;
      } else {
        html += `<div class="section-block"><div class="section-items">`;
        items.forEach((it, idx) => {
          const v = it.video;
          html += `
            <div class="lecture-row">
              <span class="muted small mono">${idx + 1}.</span>
              <div class="lecture-title" data-play-pl-vid="${v.id}">
                ${esc(v.title)}
                <div class="muted small">${esc(v.course_name || 'Uncategorised')}</div>
              </div>
              <span class="muted small mono">${fmtDur(v.duration_sec)}</span>
              ${p.can_edit ? `
                <button class="btn btn-xs" data-move-up="${idx}" ${idx === 0 ? 'disabled' : ''}>↑</button>
                <button class="btn btn-xs" data-move-dn="${idx}" ${idx === items.length - 1 ? 'disabled' : ''}>↓</button>
                <button class="btn btn-xs btn-danger" data-rm-pl-vid="${v.id}">✕</button>
              ` : ''}
              <button class="btn btn-xs btn-primary" data-play-pl-vid="${v.id}">▶</button>
            </div>`;
        });
        html += `</div></div>`;
      }

      main.innerHTML = html;
      $('#backPlBtn').addEventListener('click', () => renderPlaylistsTab());
      if (queue.length > 0) {
        $('#playAllPlBtn').addEventListener('click', () => openVideoPlayer(queue[0].id, queue, p.name));
      }
      if (p.can_edit) {
        $('#editPlBtn').addEventListener('click', () => openPlaylistEditorModal(p, () => openPlaylistDetail(p.id)));
        $('#delPlBtn').addEventListener('click', async () => {
          if (!confirm(`Delete playlist "${p.name}"?`)) return;
          try { await api(`/api/playlists/${p.id}`, { method: 'DELETE' }); toast('Playlist deleted'); renderPlaylistsTab(); } catch (e) { toast(e.message, true); }
        });
      }
      for (const el of main.querySelectorAll('[data-play-pl-vid]')) {
        el.addEventListener('click', () => openVideoPlayer(Number(el.dataset.playPlVid), queue, p.name));
      }
      for (const el of main.querySelectorAll('[data-rm-pl-vid]')) {
        el.addEventListener('click', async () => {
          try { await api(`/api/playlists/${p.id}/items/${el.dataset.rmPlVid}`, { method: 'DELETE' }); openPlaylistDetail(p.id); } catch (e) { toast(e.message, true); }
        });
      }
      const reorder = async (idx, dir) => {
        const ids = items.map((x) => x.video.id);
        const swap = idx + dir;
        if (swap < 0 || swap >= ids.length) return;
        [ids[idx], ids[swap]] = [ids[swap], ids[idx]];
        try { await api(`/api/playlists/${p.id}/reorder`, { method: 'PUT', body: { video_ids: ids } }); openPlaylistDetail(p.id); } catch (e) { toast(e.message, true); }
      };
      for (const el of main.querySelectorAll('[data-move-up]')) el.addEventListener('click', () => reorder(Number(el.dataset.moveUp), -1));
      for (const el of main.querySelectorAll('[data-move-dn]')) el.addEventListener('click', () => reorder(Number(el.dataset.moveDn), 1));
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function openPlaylistEditorModal(existing, onSaved) {
    openModal(
      existing ? 'Edit Playlist' : 'Create Playlist',
      `<div class="stack">
        <label>Name <input type="text" id="plNameIn" value="${esc(existing ? existing.name : '')}" placeholder="e.g. Exam Prep"></label>
        <label>Description <textarea id="plDescIn" rows="2" placeholder="Optional note...">${esc(existing ? existing.description : '')}</textarea></label>
        <label class="row" style="flex-direction:row;gap:8px;cursor:pointer;">
          <input type="checkbox" id="plPublicIn" ${existing && existing.is_public ? 'checked' : ''}>
          <span>Share with everyone (all logged-in users can view and play)</span>
        </label>
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: existing ? 'Save Changes' : 'Create',
          cls: 'btn btn-primary',
          onClick: async (body, close) => {
            const name = $('#plNameIn', body).value.trim();
            const description = $('#plDescIn', body).value.trim();
            const is_public = $('#plPublicIn', body).checked;
            if (!name) return toast('Name is required', true);
            try {
              if (existing) {
                await api(`/api/playlists/${existing.id}`, { method: 'PUT', body: { name, description, is_public } });
              } else {
                await api('/api/playlists', { method: 'POST', body: { name, description, is_public } });
              }
              close();
              toast(existing ? 'Playlist updated' : 'Playlist created');
              if (onSaved) onSaved();
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );
  }

  async function openAddToPlaylistModal(videoID) {
    try {
      const res = await api('/api/playlists');
      const mine = (res.playlists || []).filter((p) => p.can_edit);
      const body = openModal(
        'Add Video to Playlist',
        `<div class="stack">
          ${mine.length > 0 ? `<div class="stack">${mine.map((p) => `
            <button type="button" class="btn" style="justify-content:space-between;" data-pick-pl="${p.id}">
              <span>${esc(p.name)}</span>
              <span class="muted small">${p.item_count} videos · ${p.is_public ? 'Shared' : 'Private'}</span>
            </button>`).join('')}</div>` : '<div class="muted small">No personal playlists yet. Create one below:</div>'}
          <hr style="border:none;border-top:1px solid var(--border);width:100%;">
          <div class="row">
            <input type="text" id="quickPlName" style="flex:1;" placeholder="Or create new playlist...">
            <button type="button" class="btn btn-primary btn-sm" id="quickPlCreateBtn">Create &amp; Add</button>
          </div>
        </div>`,
        [{ label: 'Close', cls: 'btn', onClick: (_, close) => close() }]
      );

      for (const btn of body.querySelectorAll('[data-pick-pl]')) {
        btn.addEventListener('click', async () => {
          try {
            await api(`/api/playlists/${btn.dataset.pickPl}/items`, { method: 'POST', body: { video_id: videoID } });
            closeModal();
            toast('Added to playlist');
          } catch (e) { toast(e.message, true); }
        });
      }
      $('#quickPlCreateBtn', body).addEventListener('click', async () => {
        const name = $('#quickPlName', body).value.trim();
        if (!name) return toast('Enter a playlist name', true);
        try {
          const created = await api('/api/playlists', { method: 'POST', body: { name, is_public: false } });
          await api(`/api/playlists/${created.playlist.id}/items`, { method: 'POST', body: { video_id: videoID } });
          closeModal();
          toast(`Added to "${name}"`);
        } catch (e) { toast(e.message, true); }
      });
    } catch (e) { toast(e.message, true); }
  }

  // =========================================================================
  // PUBLIC CHAT TAB (Dedicated chat.db)
  // =========================================================================
  async function renderChatTab() {
    const main = $('#mainContent');
    main.innerHTML = `
      <div class="chat-shell">
        <div class="chat-header">
          <div>
            <strong>Public Chat</strong>
            <span class="muted small" style="margin-left:8px;">Visible to all users · Admin messages show an Admin avatar</span>
          </div>
          <div class="row">
            ${isAdmin() ? `<button class="btn btn-xs btn-danger" id="chatFlushShortcutBtn">Flush Old Chats</button>` : ''}
          </div>
        </div>
        <div class="chat-messages" id="chatMessagesBox"><div class="muted">Loading messages...</div></div>
        <div class="chat-composer">
          <div id="chatDraftRefBar" class="hidden row small"></div>
          <div class="chat-composer-row">
            <button type="button" class="btn btn-sm" id="chatAttachBtn" title="Attach link to a course or video">🔗 Link</button>
            <textarea id="chatInput" placeholder="Write a message to everyone... (Enter to send, Shift+Enter for newline)"></textarea>
            <button type="button" class="btn btn-primary" id="chatSendBtn">Send</button>
          </div>
        </div>
      </div>`;

    if (isAdmin()) {
      $('#chatFlushShortcutBtn').addEventListener('click', () => {
        state.adminSubtab = 'chat';
        switchTab('admin');
      });
    }
    $('#chatAttachBtn').addEventListener('click', openChatLinkPickerModal);
    $('#chatSendBtn').addEventListener('click', sendChatMessage);
    $('#chatInput').addEventListener('keydown', (e) => {
      if (e.key === 'Enter' && !e.shiftKey) {
        e.preventDefault();
        sendChatMessage();
      }
    });

    renderChatDraftRef();
    await loadAndRenderChat();
  }

  async function loadAndRenderChat() {
    try {
      const res = await api('/api/chat/messages?limit=150');
      state.chatMessages = res.messages || [];
      state.chatLoaded = true;
      renderChatMessagesList();
    } catch (err) {
      const box = $('#chatMessagesBox');
      if (box) box.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderChatMessagesList() {
    const box = $('#chatMessagesBox');
    if (!box) return;
    if (state.chatMessages.length === 0) {
      box.innerHTML = `<div class="muted" style="margin:auto;">No messages yet. Say hello or share a course!</div>`;
      return;
    }
    box.innerHTML = state.chatMessages.map(renderChatMsgHTML).join('');
    wireChatMessageActions(box);
    box.scrollTop = box.scrollHeight;
  }

  function appendChatMessageDOM(msg) {
    const box = $('#chatMessagesBox');
    if (!box) return;
    if (state.chatMessages.length === 1) {
      renderChatMessagesList();
      return;
    }
    const wrap = document.createElement('div');
    wrap.innerHTML = renderChatMsgHTML(msg);
    const node = wrap.firstElementChild;
    box.appendChild(node);
    wireChatMessageActions(node);
    box.scrollTop = box.scrollHeight;
  }

  function renderChatMsgHTML(m) {
    const adminMsg = m.user_role === 'admin';
    const avClass = adminMsg ? 'avatar admin-avatar' : 'avatar';
    const avText = adminMsg ? '★' : initialLetter(m.display_name || m.username);
    return `
      <div class="chat-msg ${adminMsg ? 'from-admin' : ''}" data-msg-id="${m.id}">
        <span class="${avClass}" title="${adminMsg ? 'Administrator' : 'User'}">${avText}</span>
        <div class="chat-msg-body">
          <div class="chat-msg-meta">
            <strong>${esc(m.display_name || m.username)}</strong>
            ${adminMsg ? `<span class="role-pill">ADMIN</span>` : ''}
            <span class="muted small">${fmtTime(m.created_at)}</span>
            <span class="spacer"></span>
            ${isAdmin() ? `<button class="btn btn-xs btn-ghost" data-del-chat="${m.id}" title="Delete message">✕</button>` : ''}
          </div>
          ${m.body ? `<div class="chat-msg-text">${esc(m.body)}</div>` : ''}
          ${m.ref_type && m.ref_id ? `
            <div class="chat-ref-card" data-chat-ref-type="${esc(m.ref_type)}" data-chat-ref-id="${m.ref_id}">
              <span>${m.ref_type === 'course' ? '📚 Course:' : '▶ Video:'}</span>
              <span>${esc(m.ref_title || ('#' + m.ref_id))}</span>
            </div>` : ''}
        </div>
      </div>`;
  }

  function wireChatMessageActions(root) {
    for (const el of root.querySelectorAll('[data-chat-ref-type]')) {
      el.addEventListener('click', () => {
        const t = el.dataset.chatRefType;
        const id = Number(el.dataset.chatRefId);
        if (t === 'course') openCourseDetail(id);
        else if (t === 'video') openVideoPlayer(id);
      });
    }
    for (const el of root.querySelectorAll('[data-del-chat]')) {
      el.addEventListener('click', async () => {
        try { await api(`/api/admin/chat/messages/${el.dataset.delChat}`, { method: 'DELETE' }); } catch (e) { toast(e.message, true); }
      });
    }
  }

  function renderChatDraftRef() {
    const bar = $('#chatDraftRefBar');
    if (!bar) return;
    if (!state.chatDraftRef) {
      bar.classList.add('hidden');
      bar.innerHTML = '';
      return;
    }
    bar.classList.remove('hidden');
    bar.innerHTML = `
      <span class="tag-pill">Attached ${esc(state.chatDraftRef.type)}: ${esc(state.chatDraftRef.title)}</span>
      <button type="button" class="btn btn-xs btn-ghost" id="clearChatRefBtn">Remove</button>`;
    $('#clearChatRefBtn').addEventListener('click', () => { state.chatDraftRef = null; renderChatDraftRef(); });
  }

  async function sendChatMessage() {
    const input = $('#chatInput');
    const body = input.value.trim();
    const ref = state.chatDraftRef;
    if (!body && !ref) return;
    try {
      await api('/api/chat/messages', {
        method: 'POST',
        body: {
          body,
          ref_type: ref ? ref.type : '',
          ref_id: ref ? ref.id : 0,
        },
      });
      input.value = '';
      state.chatDraftRef = null;
      renderChatDraftRef();
    } catch (e) { toast(e.message, true); }
  }

  function openShareToChatModal(refType, refID, refTitle) {
    openModal(
      'Share to Public Chat',
      `<div class="stack">
        <div class="info-banner">${refType === 'course' ? '📚 Course' : '▶ Video'}: <strong>${esc(refTitle)}</strong></div>
        <label>Message (optional)
          <textarea id="shareChatNote" rows="3" placeholder="Add a note for everyone..."></textarea>
        </label>
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: 'Post to Chat',
          cls: 'btn btn-primary',
          onClick: async (body, close) => {
            try {
              await api('/api/chat/messages', {
                method: 'POST',
                body: { body: $('#shareChatNote', body).value.trim(), ref_type: refType, ref_id: refID },
              });
              close();
              toast('Shared in Public Chat!');
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );
  }

  function openChatLinkPickerModal() {
    const body = openModal(
      'Attach Video or Course Link',
      `<div class="stack">
        <div class="row">
          <select id="linkKindSel">
            <option value="course">Course</option>
            <option value="video">Video</option>
          </select>
          <input type="search" id="linkSearchIn" style="flex:1;" placeholder="Search by name...">
          <button type="button" class="btn btn-sm" id="linkSearchBtn">Search</button>
        </div>
        <div class="fs-list" id="linkResults"><div class="fs-row muted">Type a name and click Search</div></div>
      </div>`,
      [{ label: 'Close', cls: 'btn', onClick: (_, close) => close() }]
    );

    const runSearch = async () => {
      const kind = $('#linkKindSel', body).value;
      const q = $('#linkSearchIn', body).value.trim();
      const box = $('#linkResults', body);
      box.innerHTML = `<div class="fs-row muted">Searching...</div>`;
      try {
        if (kind === 'course') {
          const r = await api('/api/courses?q=' + encodeURIComponent(q));
          const list = (r.courses || []).slice(0, 30);
          box.innerHTML = list.length ? list.map((c) => `<div class="fs-row" data-pick-id="${c.id}" data-pick-title="${esc(c.name)}">📚 ${esc(c.name)}</div>`).join('') : `<div class="fs-row muted">No courses found</div>`;
        } else {
          const r = await api('/api/videos?limit=30&q=' + encodeURIComponent(q));
          const list = r.videos || [];
          box.innerHTML = list.length ? list.map((v) => {
            const label = v.course_name ? `${v.course_name} — ${v.title}` : v.title;
            return `<div class="fs-row" data-pick-id="${v.id}" data-pick-title="${esc(label)}">▶ ${esc(label)}</div>`;
          }).join('') : `<div class="fs-row muted">No videos found</div>`;
        }
        for (const row of box.querySelectorAll('[data-pick-id]')) {
          row.addEventListener('click', () => {
            state.chatDraftRef = { type: kind, id: Number(row.dataset.pickId), title: row.dataset.pickTitle };
            renderChatDraftRef();
            closeModal();
          });
        }
      } catch (e) { box.innerHTML = `<div class="fs-row muted">${esc(e.message)}</div>`; }
    };

    $('#linkSearchBtn', body).addEventListener('click', runSearch);
    $('#linkSearchIn', body).addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); runSearch(); } });
    runSearch();
  }

  // =========================================================================
  // TAG MODALS (Admin Only — Flat Tags with Live Search)
  // =========================================================================
  function openSingleTagModal(targetType, targetID, currentTags, onSaved) {
    const curSet = new Set((currentTags || []).map((t) => t.id));
    const body = openModal(
      `Edit ${targetType === 'course' ? 'Course' : 'Video'} Tags`,
      `<div class="stack">
        <div class="row">
          <input type="search" id="modalTagSearchIn" style="flex:1;" placeholder="Search ${state.tags.length} existing tags...">
          <span class="muted small" id="modalTagCount">${curSet.size} selected</span>
        </div>
        <div class="modal-tag-grid" id="modalTagChecks">
          ${state.tags.length ? state.tags.map((t) => `
            <label class="tag-chip ${curSet.has(t.id) ? 'active' : ''}" data-tag-name="${esc(t.name.toLowerCase())}" style="flex-direction:row;">
              <input type="checkbox" value="${t.id}" ${curSet.has(t.id) ? 'checked' : ''} style="margin:0;">
              <span>${esc(t.name)}</span>
            </label>`).join('') : '<span class="muted small">No tags created yet.</span>'}
        </div>
        <label>Add New Tags (comma-separated)
          <input type="text" id="newTagNamesIn" placeholder="e.g. Aspen HYSYS, Piping, Safety">
        </label>
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: 'Save Tags',
          cls: 'btn btn-primary',
          onClick: async (b, close) => {
            const tag_ids = [...b.querySelectorAll('#modalTagChecks input:checked')].map((el) => Number(el.value));
            const tag_names = $('#newTagNamesIn', b).value.split(',').map((s) => s.trim()).filter(Boolean);
            const url = targetType === 'course' ? `/api/admin/courses/${targetID}/tags` : `/api/admin/videos/${targetID}/tags`;
            try {
              await api(url, { method: 'PUT', body: { tag_ids, tag_names } });
              await refreshBootstrap();
              close();
              toast('Tags updated');
              if (onSaved) onSaved();
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );

    const searchIn = $('#modalTagSearchIn', body);
    const grid = $('#modalTagChecks', body);
    const countLbl = $('#modalTagCount', body);
    searchIn.addEventListener('input', (e) => {
      const q = e.target.value.toLowerCase().trim();
      for (const lbl of grid.querySelectorAll('label[data-tag-name]')) {
        lbl.classList.toggle('hidden', q !== '' && !lbl.dataset.tagName.includes(q));
      }
    });
    grid.addEventListener('change', (e) => {
      if (e.target.type === 'checkbox') {
        e.target.closest('label').classList.toggle('active', e.target.checked);
        countLbl.textContent = `${grid.querySelectorAll('input:checked').length} selected`;
      }
    });
  }

  function openBulkTagModal(kind, ids, onSaved) {
    const body = openModal(
      `Bulk Tag ${ids.length} ${kind === 'courses' ? 'Course(s)' : 'Video(s)'}`,
      `<div class="stack">
        <input type="search" id="bulkTagSearchIn" placeholder="Filter existing tags...">
        <label>Add Existing Tags</label>
        <div class="modal-tag-grid" id="bulkAddTags">
          ${state.tags.map((t) => `<label class="tag-chip" data-tag-name="${esc(t.name.toLowerCase())}" style="flex-direction:row;"><input type="checkbox" value="${t.id}"><span>${esc(t.name)}</span></label>`).join('') || '<span class="muted small">None yet</span>'}
        </div>
        <label>And/Or Create &amp; Add New Tags (comma-separated)
          <input type="text" id="bulkNewTagNames" placeholder="e.g. Uncategorised, Turkish A1">
        </label>
        ${state.tags.length ? `
          <label>Remove Existing Tags</label>
          <div class="modal-tag-grid" id="bulkRemTags">
            ${state.tags.map((t) => `<label class="tag-chip" data-tag-name="${esc(t.name.toLowerCase())}" style="flex-direction:row;"><input type="checkbox" value="${t.id}"><span>${esc(t.name)}</span></label>`).join('')}
          </div>` : ''}
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: 'Apply to Selected',
          cls: 'btn btn-primary',
          onClick: async (b, close) => {
            const add_tag_ids = [...b.querySelectorAll('#bulkAddTags input:checked')].map((el) => Number(el.value));
            const remove_tag_ids = [...b.querySelectorAll('#bulkRemTags input:checked')].map((el) => Number(el.value));
            const add_tag_names = $('#bulkNewTagNames', b).value.split(',').map((s) => s.trim()).filter(Boolean);
            const url = kind === 'courses' ? '/api/admin/courses/bulk-tags' : '/api/admin/videos/bulk-tags';
            const payload = kind === 'courses'
              ? { course_ids: ids, add_tag_ids, add_tag_names, remove_tag_ids }
              : { video_ids: ids, add_tag_ids, add_tag_names, remove_tag_ids };
            try {
              await api(url, { method: 'POST', body: payload });
              await refreshBootstrap();
              close();
              toast('Bulk tags applied');
              if (onSaved) onSaved();
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );

    $('#bulkTagSearchIn', body).addEventListener('input', (e) => {
      const q = e.target.value.toLowerCase().trim();
      for (const lbl of body.querySelectorAll('label[data-tag-name]')) {
        lbl.classList.toggle('hidden', q !== '' && !lbl.dataset.tagName.includes(q));
      }
    });
    for (const grid of body.querySelectorAll('.modal-tag-grid')) {
      grid.addEventListener('change', (e) => {
        if (e.target.type === 'checkbox') e.target.closest('label').classList.toggle('active', e.target.checked);
      });
    }
  }

  // =========================================================================
  // ADMIN TAB
  // =========================================================================
  async function renderAdminTab() {
    const main = $('#mainContent');
    main.innerHTML = `<div class="muted">Loading admin dashboard...</div>`;
    try {
      await refreshBootstrap();
      const s = state.stats;

      let html = `
        <div class="stats-grid">
          <div class="stat-box"><div class="stat-val">${s.course_count || 0}</div><div class="stat-lbl">Courses</div></div>
          <div class="stat-box"><div class="stat-val">${s.video_count || 0}</div><div class="stat-lbl">Videos (${s.uncat_count || 0} Uncat)</div></div>
          <div class="stat-box"><div class="stat-val">${s.artifact_count || 0}</div><div class="stat-lbl">Companion Files</div></div>
          <div class="stat-box"><div class="stat-val">${s.subtitle_count || 0}</div><div class="stat-lbl">Subtitles</div></div>
          <div class="stat-box"><div class="stat-val">${s.tag_count || 0}</div><div class="stat-lbl">Flat Tags</div></div>
          <div class="stat-box"><div class="stat-val">${s.user_count || 0} / ${state.maxUsers}</div><div class="stat-lbl">Users</div></div>
        </div>

        <div class="subtabs">
          <button class="btn btn-sm ${state.adminSubtab === 'roots' ? 'btn-primary' : ''}" data-asub="roots">Directories &amp; Scan</button>
          <button class="btn btn-sm ${state.adminSubtab === 'folders' ? 'btn-primary' : ''}" data-asub="folders">Course ↔ Uncategorised</button>
          <button class="btn btn-sm ${state.adminSubtab === 'tags' ? 'btn-primary' : ''}" data-asub="tags">Tags</button>
          <button class="btn btn-sm ${state.adminSubtab === 'users' ? 'btn-primary' : ''}" data-asub="users">Users (${s.user_count || 0}/${state.maxUsers})</button>
          <button class="btn btn-sm ${state.adminSubtab === 'chat' ? 'btn-primary' : ''}" data-asub="chat">Chat DB Flush</button>
          <button class="btn btn-sm ${state.adminSubtab === 'health' ? 'btn-primary' : ''}" data-asub="health">Health</button>
        </div>
        <div id="adminSubContent"></div>`;

      main.innerHTML = html;
      for (const btn of main.querySelectorAll('[data-asub]')) {
        btn.addEventListener('click', () => {
          state.adminSubtab = btn.dataset.asub;
          renderAdminTab();
        });
      }

      if (state.adminSubtab === 'roots') await renderAdminRootsPanel();
      else if (state.adminSubtab === 'folders') await renderAdminFoldersPanel();
      else if (state.adminSubtab === 'tags') renderAdminTagsPanel();
      else if (state.adminSubtab === 'users') await renderAdminUsersPanel();
      else if (state.adminSubtab === 'chat') await renderAdminChatPanel();
      else if (state.adminSubtab === 'health') await renderAdminHealthPanel();
    } catch (err) {
      main.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  async function renderAdminRootsPanel() {
    const box = $('#adminSubContent');
    const s = state.stats;
    box.innerHTML = `
      <div class="panel">
        <div class="row" style="margin-bottom:12px;">
          <strong>Library Directories</strong>
          <span class="spacer"></span>
          <button class="btn btn-sm btn-primary" id="addRootBtn">+ Add Directory</button>
          <button class="btn btn-sm" id="scanAllBtn">⟳ Scan All</button>
          <button class="btn btn-sm" id="batchThumbsBtn" title="Pre-generate JPEG thumbnails for all videos">Generate Missing Thumbs (${s.missing_thumbs || 0})</button>
          <button class="btn btn-sm" id="cleanOrphanThumbsBtn" title="Delete leftover .jpg thumbnails whose videos were pruned">Clean Orphan Thumbs</button>
          <button class="btn btn-sm" id="compactDBBtn" title="Run WAL checkpoint + SQLite VACUUM on library.db">Compact DB</button>
          ${s.missing_count > 0 ? `<button class="btn btn-sm btn-danger" id="pruneMissingBtn">Prune Missing (${s.missing_count})</button>` : ''}
        </div>
        <div class="table-wrap">
          <table class="data-table">
            <thead><tr><th>Label</th><th>Path</th><th>Default Mode</th><th>Courses / Videos</th><th>Last Scan</th><th>Actions</th></tr></thead>
            <tbody>
              ${state.roots.length === 0 ? `<tr><td colspan="6" class="muted">No directories added yet. Click <strong>+ Add Directory</strong> to browse host folders (e.g. D:\\Tutorial_Engg).</td></tr>` : ''}
              ${state.roots.map((r) => `
                <tr>
                  <td><strong>${esc(r.label)}</strong></td>
                  <td class="mono small">${esc(r.path)}</td>
                  <td><span class="tag-pill">${r.scan_mode === 'courses' ? 'Courses' : 'Uncategorised'}</span></td>
                  <td>${r.course_count} courses · ${r.video_count} videos</td>
                  <td class="small muted">${fmtTime(r.last_scan_at)}</td>
                  <td class="row">
                    <button class="btn btn-xs btn-primary" data-scan-root="${r.id}">Scan</button>
                    <button class="btn btn-xs" data-flip-root="${r.id}" data-mode="${r.scan_mode === 'courses' ? 'uncategorised' : 'courses'}">Switch Mode</button>
                    <button class="btn btn-xs btn-danger" data-del-root="${r.id}">Remove</button>
                  </td>
                </tr>`).join('')}
            </tbody>
          </table>
        </div>
      </div>`;

    $('#addRootBtn').addEventListener('click', openAddRootModal);
    $('#scanAllBtn').addEventListener('click', async () => {
      try { await api('/api/admin/scan', { method: 'POST', body: { root_id: 0 } }); toast('Library scan started'); } catch (e) { toast(e.message, true); }
    });
    $('#batchThumbsBtn').addEventListener('click', async () => {
      try { await api('/api/admin/thumbs/batch', { method: 'POST' }); toast('Batch thumbnail generation started'); } catch (e) { toast(e.message, true); }
    });
    $('#cleanOrphanThumbsBtn').addEventListener('click', async () => {
      try {
        const r = await api('/api/admin/thumbs/clean-orphans', { method: 'POST' });
        toast(r.removed > 0 ? `Removed ${r.removed} orphan thumbnail(s) (${fmtBytes(r.reclaimed_bytes)} freed)` : 'No orphaned thumbnails found');
      } catch (e) { toast(e.message, true); }
    });
    $('#compactDBBtn').addEventListener('click', async () => {
      if (!confirm('Compact library.db (WAL checkpoint + VACUUM)?')) return;
      try {
        const r = await api('/api/admin/db/compact', { method: 'POST' });
        toast(`DB compacted: ${fmtBytes(r.before_bytes)} → ${fmtBytes(r.after_bytes)}`);
      } catch (e) { toast(e.message, true); }
    });
    const pruneBtn = $('#pruneMissingBtn');
    if (pruneBtn) {
      pruneBtn.addEventListener('click', async () => {
        if (!confirm('Remove database entries for missing/deleted files (and clean orphaned thumbnails)?')) return;
        try {
          const r = await api('/api/admin/prune', { method: 'POST' });
          const thumbNote = r.orphan_thumbs_removed > 0 ? ` + ${r.orphan_thumbs_removed} orphan thumb(s)` : '';
          toast(`Pruned ${r.pruned} missing entries${thumbNote}`);
          renderAdminTab();
        } catch (e) { toast(e.message, true); }
      });
    }
    for (const b of box.querySelectorAll('[data-scan-root]')) {
      b.addEventListener('click', async () => {
        try { await api('/api/admin/scan', { method: 'POST', body: { root_id: Number(b.dataset.scanRoot) } }); toast('Scan started'); } catch (e) { toast(e.message, true); }
      });
    }
    for (const b of box.querySelectorAll('[data-flip-root]')) {
      b.addEventListener('click', async () => {
        try {
          await api(`/api/admin/roots/${b.dataset.flipRoot}`, { method: 'PUT', body: { scan_mode: b.dataset.mode } });
          toast('Default mode updated — run Scan to apply');
          renderAdminTab();
        } catch (e) { toast(e.message, true); }
      });
    }
    for (const b of box.querySelectorAll('[data-del-root]')) {
      b.addEventListener('click', async () => {
        if (!confirm('Remove this directory from the library database? Source files on disk are NOT touched.')) return;
        try { await api(`/api/admin/roots/${b.dataset.delRoot}`, { method: 'DELETE' }); toast('Directory removed'); renderAdminTab(); } catch (e) { toast(e.message, true); }
      });
    }
  }

  function openAddRootModal() {
    const body = openModal(
      'Add Library Directory',
      `<div class="stack">
        <div class="row">
          <input type="text" id="rootPathIn" style="flex:1;" placeholder="e.g. D:\\Tutorial_Engg or /mnt/videos">
          <button type="button" class="btn btn-sm" id="browseHostBtn">Browse Host</button>
        </div>
        <div id="hostBrowserWrap" class="stack hidden">
          <div class="row small" id="fsShortcuts"></div>
          <div class="row small">
            <button type="button" class="btn btn-xs" id="fsUpBtn">↑ Up</button>
            <span class="mono muted" id="fsCurPath"></span>
            <span class="spacer"></span>
            <button type="button" class="btn btn-xs btn-primary" id="fsUseHereBtn">Use This Folder</button>
          </div>
          <div class="fs-list" id="fsEntries"></div>
        </div>
        <label>Label (optional)
          <input type="text" id="rootLabelIn" placeholder="e.g. Engineering Courses">
        </label>
        <label>Scan Mode
          <select id="rootModeIn">
            <option value="courses">Courses (each immediate subfolder = 1 Course; loose root files = Uncategorised)</option>
            <option value="uncategorised">Uncategorised / Loose Videos (no automatic Courses)</option>
          </select>
        </label>
        <label class="row" style="flex-direction:row;gap:8px;cursor:pointer;">
          <input type="checkbox" id="rootAutoScan" checked> Start scanning immediately
        </label>
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: 'Add Directory',
          cls: 'btn btn-primary',
          onClick: async (b, close) => {
            const path = $('#rootPathIn', b).value.trim();
            const label = $('#rootLabelIn', b).value.trim();
            const scan_mode = $('#rootModeIn', b).value;
            const auto_scan = $('#rootAutoScan', b).checked;
            if (!path) return toast('Directory path is required', true);
            try {
              await api('/api/admin/roots', { method: 'POST', body: { path, label, scan_mode, auto_scan } });
              close();
              toast(auto_scan ? 'Directory added & scan started!' : 'Directory added');
              renderAdminTab();
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );

    let fsParent = '';
    let fsCurrent = '';
    async function loadFS(p) {
      const wrap = $('#hostBrowserWrap', body);
      wrap.classList.remove('hidden');
      try {
        const res = await api('/api/admin/fs?path=' + encodeURIComponent(p || ''));
        fsCurrent = res.path || '';
        fsParent = res.parent || '';
        $('#fsCurPath', body).textContent = fsCurrent || '(Drives)';
        $('#fsShortcuts', body).innerHTML = (res.shortcuts || []).map((sc) =>
          `<button type="button" class="btn btn-xs" data-fs-go="${esc(sc.path)}">${esc(sc.name)}</button>`
        ).join('');
        $('#fsEntries', body).innerHTML = (res.entries || []).length
          ? res.entries.map((d) => `<div class="fs-row" data-fs-go="${esc(d.path)}">📁 ${esc(d.name)}</div>`).join('')
          : `<div class="fs-row muted">No subfolders</div>`;

        for (const el of body.querySelectorAll('[data-fs-go]')) {
          el.addEventListener('click', () => loadFS(el.dataset.fsGo));
        }
      } catch (e) { toast(e.message, true); }
    }

    $('#browseHostBtn', body).addEventListener('click', () => loadFS($('#rootPathIn', body).value.trim()));
    $('#fsUpBtn', body).addEventListener('click', () => loadFS(fsParent));
    $('#fsUseHereBtn', body).addEventListener('click', () => {
      if (fsCurrent) $('#rootPathIn', body).value = fsCurrent;
    });
  }

  async function renderAdminFoldersPanel() {
    const box = $('#adminSubContent');
    box.innerHTML = `<div class="muted">Loading folders...</div>`;
    try {
      const res = await api('/api/admin/folders');
      const folders = res.folders || [];
      box.innerHTML = `
        <div class="panel">
          <div class="row" style="margin-bottom:10px;">
            <strong>Toggle Any Folder: Course ↔ Uncategorised</strong>
            <span class="spacer"></span>
            <input type="search" id="folderFilterIn" placeholder="Filter folders..." style="width:240px;">
          </div>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>Root</th><th>Folder Name</th><th>Content</th><th>Current Mode</th><th>Action</th></tr></thead>
              <tbody id="folderTableBody">
                ${folders.length === 0 ? `<tr><td colspan="5" class="muted">No indexed folders yet.</td></tr>` : ''}
                ${folders.map((f) => `
                  <tr data-folder-name="${esc(f.folder_rel_path.toLowerCase())}">
                    <td class="small muted">${esc(f.root_label)}</td>
                    <td><strong>${esc(f.folder_rel_path)}</strong></td>
                    <td class="small">${f.video_count} videos · ${f.artifact_count} files</td>
                    <td><span class="tag-pill">${f.effective_mode === 'course' ? 'Course' : 'Uncategorised'}</span></td>
                    <td>
                      <button class="btn btn-xs" data-toggle-folder-root="${f.root_id}" data-toggle-folder-rel="${esc(f.folder_rel_path)}" data-next-mode="${f.effective_mode === 'course' ? 'uncategorised' : 'course'}">
                        ${f.effective_mode === 'course' ? 'Move to Uncategorised' : 'Promote to Course'}
                      </button>
                    </td>
                  </tr>`).join('')}
              </tbody>
            </table>
          </div>
        </div>`;

      $('#folderFilterIn').addEventListener('input', (e) => {
        const q = e.target.value.toLowerCase().trim();
        for (const tr of box.querySelectorAll('#folderTableBody tr[data-folder-name]')) {
          tr.classList.toggle('hidden', q !== '' && !tr.dataset.folderName.includes(q));
        }
      });
      for (const b of box.querySelectorAll('[data-toggle-folder-root]')) {
        b.addEventListener('click', async () => {
          try {
            await api('/api/admin/folders/mode', {
              method: 'POST',
              body: { root_id: Number(b.dataset.toggleFolderRoot), folder_rel_path: b.dataset.toggleFolderRel, mode: b.dataset.nextMode },
            });
            toast('Folder mode updated');
            renderAdminTab();
          } catch (e) { toast(e.message, true); }
        });
      }
    } catch (err) {
      box.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  function renderAdminTagsPanel() {
    const box = $('#adminSubContent');
    box.innerHTML = `
      <div class="panel">
        <div class="row" style="margin-bottom:12px;">
          <input type="text" id="newFlatTagIn" placeholder="New flat tag name (e.g. Aspen HYSYS)" style="flex:1;max-width:280px;">
          <button class="btn btn-sm btn-primary" id="createFlatTagBtn">+ Create Tag</button>
          <span class="spacer"></span>
          <input type="search" id="adminTagFilterIn" placeholder="Search tags..." style="width:210px;">
        </div>
        <div class="table-wrap">
          <table class="data-table">
            <thead><tr><th>Tag Name</th><th>Courses</th><th>Videos (incl. inherited)</th><th>Actions</th></tr></thead>
            <tbody id="adminTagTableBody">
              ${state.tags.length === 0 ? `<tr><td colspan="4" class="muted">No tags yet.</td></tr>` : ''}
              ${state.tags.map((t) => `
                <tr data-tag-name="${esc(t.name.toLowerCase())}">
                  <td><strong>${esc(t.name)}</strong></td>
                  <td>${t.course_count}</td>
                  <td>${t.video_count}</td>
                  <td class="row">
                    <button class="btn btn-xs" data-rename-tag="${t.id}" data-cur-name="${esc(t.name)}">Rename</button>
                    ${state.tags.length > 1 ? `<button class="btn btn-xs" data-merge-tag="${t.id}" data-cur-name="${esc(t.name)}">Merge</button>` : ''}
                    <button class="btn btn-xs btn-danger" data-del-tag="${t.id}">Delete</button>
                  </td>
                </tr>`).join('')}
            </tbody>
          </table>
        </div>
      </div>`;

    const doCreate = async () => {
      const name = $('#newFlatTagIn').value.trim();
      if (!name) return;
      try { await api('/api/admin/tags', { method: 'POST', body: { name } }); toast('Tag created'); renderAdminTab(); } catch (e) { toast(e.message, true); }
    };
    $('#createFlatTagBtn').addEventListener('click', doCreate);
    $('#newFlatTagIn').addEventListener('keydown', (e) => { if (e.key === 'Enter') doCreate(); });
    $('#adminTagFilterIn').addEventListener('input', (e) => {
      const q = e.target.value.toLowerCase().trim();
      for (const tr of box.querySelectorAll('#adminTagTableBody tr[data-tag-name]')) {
        tr.classList.toggle('hidden', q !== '' && !tr.dataset.tagName.includes(q));
      }
    });

    for (const b of box.querySelectorAll('[data-rename-tag]')) {
      b.addEventListener('click', async () => {
        const next = prompt('New tag name:', b.dataset.curName);
        if (!next || next.trim() === b.dataset.curName) return;
        try { await api(`/api/admin/tags/${b.dataset.renameTag}`, { method: 'PUT', body: { name: next.trim() } }); toast('Tag renamed'); renderAdminTab(); } catch (e) { toast(e.message, true); }
      });
    }
    for (const b of box.querySelectorAll('[data-merge-tag]')) {
      b.addEventListener('click', () => openMergeTagModal(Number(b.dataset.mergeTag), b.dataset.curName));
    }
    for (const b of box.querySelectorAll('[data-del-tag]')) {
      b.addEventListener('click', async () => {
        if (!confirm('Delete this tag from all courses and videos?')) return;
        try { await api(`/api/admin/tags/${b.dataset.delTag}`, { method: 'DELETE' }); toast('Tag deleted'); renderAdminTab(); } catch (e) { toast(e.message, true); }
      });
    }
  }

  function openMergeTagModal(sourceID, sourceName) {
    const candidates = state.tags.filter((t) => t.id !== sourceID);
    const body = openModal(
      `Merge Tag "${sourceName}"`,
      `<div class="stack">
        <div class="info-banner">
          All courses and videos tagged with <strong>${esc(sourceName)}</strong> will be moved to the target tag below, and <strong>${esc(sourceName)}</strong> will be deleted.
        </div>
        <input type="search" id="mergeTargetSearchIn" placeholder="Filter target tags...">
        <label>Merge into target tag
          <select id="mergeTargetSel" size="8" style="min-height:170px;">
            ${candidates.map((t) => `<option value="${t.id}" data-name="${esc(t.name.toLowerCase())}">${esc(t.name)} (${t.course_count} courses · ${t.video_count} videos)</option>`).join('')}
          </select>
        </label>
      </div>`,
      [
        { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
        {
          label: 'Merge Tags',
          cls: 'btn btn-danger',
          onClick: async (b, close) => {
            const sel = $('#mergeTargetSel', b);
            const targetID = Number(sel.value);
            if (!targetID) return toast('Please choose a target tag', true);
            const targetOpt = sel.options[sel.selectedIndex];
            if (!confirm(`Merge "${sourceName}" into "${targetOpt.textContent}"? This cannot be undone.`)) return;
            try {
              await api('/api/admin/tags/merge', {
                method: 'POST',
                body: { source_tag_id: sourceID, target_tag_id: targetID },
              });
              close();
              toast(`Merged "${sourceName}" cleanly`);
              renderAdminTab();
            } catch (e) { toast(e.message, true); }
          },
        },
      ]
    );
    const sel = $('#mergeTargetSel', body);
    if (sel.options.length > 0) sel.selectedIndex = 0;
    $('#mergeTargetSearchIn', body).addEventListener('input', (e) => {
      const q = e.target.value.toLowerCase().trim();
      let firstVisible = -1;
      for (let i = 0; i < sel.options.length; i++) {
        const opt = sel.options[i];
        const hide = q !== '' && !opt.dataset.name.includes(q);
        opt.hidden = hide;
        if (!hide && firstVisible === -1) firstVisible = i;
      }
      if (firstVisible >= 0 && sel.options[sel.selectedIndex] && sel.options[sel.selectedIndex].hidden) {
        sel.selectedIndex = firstVisible;
      }
    });
  }

  async function renderAdminHealthPanel() {
    const box = $('#adminSubContent');
    box.innerHTML = `<div class="muted">Running library health check...</div>`;
    try {
      const res = await api('/api/admin/health');
      const h = res.health || {};
      const zeroVids = h.zero_duration_videos || [];
      const docsCourses = h.docs_only_courses || [];

      box.innerHTML = `
        <div class="stats-grid">
          <div class="stat-box"><div class="stat-val">${fmtBytes(h.library_db_bytes)}</div><div class="stat-lbl">library.db</div></div>
          <div class="stat-box"><div class="stat-val">${fmtBytes(h.library_wal_bytes)}</div><div class="stat-lbl">library.db-wal</div></div>
          <div class="stat-box"><div class="stat-val">${fmtBytes(h.chat_db_bytes)}</div><div class="stat-lbl">chat.db</div></div>
          <div class="stat-box"><div class="stat-val">${h.orphan_thumb_count || 0}</div><div class="stat-lbl">Orphan Thumbs (${fmtBytes(h.orphan_thumb_bytes)})</div></div>
          <div class="stat-box"><div class="stat-val">${h.untagged_course_count || 0}</div><div class="stat-lbl">Untagged Courses</div></div>
          <div class="stat-box"><div class="stat-val">${zeroVids.length}</div><div class="stat-lbl">Zero-Duration Videos</div></div>
        </div>

        <div class="panel">
          <div class="row">
            <strong>Maintenance Actions</strong>
            <span class="spacer"></span>
            <button class="btn btn-sm" id="healthJumpUntaggedBtn">View Untagged Courses (${h.untagged_course_count || 0})</button>
            <button class="btn btn-sm" id="healthCleanOrphansBtn">Clean Orphan Thumbs (${h.orphan_thumb_count || 0})</button>
            <button class="btn btn-sm btn-primary" id="healthCompactDBBtn">Compact DB (VACUUM)</button>
          </div>
        </div>

        <div class="panel">
          <div class="row" style="margin-bottom:10px;">
            <strong>Zero-Duration / Possibly Corrupt Videos (${zeroVids.length})</strong>
            <span class="muted small">Probed files reporting 0s duration</span>
          </div>
          ${zeroVids.length === 0 ? `<div class="muted small">All probed videos have valid durations!</div>` : `
            <div class="table-wrap">
              <table class="data-table">
                <thead><tr><th>Title</th><th>Course</th><th>File Path</th><th>Size</th></tr></thead>
                <tbody>
                  ${zeroVids.map((zv) => `
                    <tr>
                      <td><strong>${esc(zv.title)}</strong></td>
                      <td class="small muted">${esc(zv.course_name || 'Uncategorised')}</td>
                      <td class="mono small">${esc(zv.file_path)}</td>
                      <td class="small">${fmtBytes(zv.size_bytes)}</td>
                    </tr>`).join('')}
                </tbody>
              </table>
            </div>`}
        </div>

        <div class="panel">
          <div class="row" style="margin-bottom:10px;">
            <strong>Docs-Only Courses (${docsCourses.length})</strong>
            <span class="muted small">Course folders containing companion files (PDF/Excel/docs) with 0 video files</span>
          </div>
          ${docsCourses.length === 0 ? `<div class="muted small">No docs-only course folders.</div>` : `
            <div class="table-wrap">
              <table class="data-table">
                <thead><tr><th>Course</th><th>Root</th><th>Files</th><th>Folder Path</th><th></th></tr></thead>
                <tbody>
                  ${docsCourses.map((dc) => `
                    <tr>
                      <td><strong>${esc(dc.name)}</strong></td>
                      <td class="small muted">${esc(dc.root_label)}</td>
                      <td class="small">${dc.artifact_count}</td>
                      <td class="mono small">${esc(dc.dir_path)}</td>
                      <td><button class="btn btn-xs" data-health-open-course="${dc.id}">Open</button></td>
                    </tr>`).join('')}
                </tbody>
              </table>
            </div>`}
        </div>`;

      $('#healthJumpUntaggedBtn').addEventListener('click', () => {
        state.courseFilter.tags.clear();
        state.courseFilter.untagged = true;
        switchTab('courses');
      });
      $('#healthCleanOrphansBtn').addEventListener('click', async () => {
        try {
          const r = await api('/api/admin/thumbs/clean-orphans', { method: 'POST' });
          toast(r.removed > 0 ? `Removed ${r.removed} orphan thumbnail(s) (${fmtBytes(r.reclaimed_bytes)} freed)` : 'No orphaned thumbnails found');
          renderAdminHealthPanel();
        } catch (e) { toast(e.message, true); }
      });
      $('#healthCompactDBBtn').addEventListener('click', async () => {
        if (!confirm('Compact library.db (WAL checkpoint + VACUUM)?')) return;
        try {
          const r = await api('/api/admin/db/compact', { method: 'POST' });
          toast(`DB compacted: ${fmtBytes(r.before_bytes)} → ${fmtBytes(r.after_bytes)}`);
          renderAdminHealthPanel();
        } catch (e) { toast(e.message, true); }
      });
      for (const b of box.querySelectorAll('[data-health-open-course]')) {
        b.addEventListener('click', () => openCourseDetail(Number(b.dataset.healthOpenCourse)));
      }
    } catch (err) {
      box.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  async function renderAdminUsersPanel() {
    const box = $('#adminSubContent');
    box.innerHTML = `<div class="muted">Loading users...</div>`;
    try {
      const res = await api('/api/admin/users');
      const users = res.users || [];
      const atLimit = users.length >= (res.max_users || 5);
      box.innerHTML = `
        <div class="panel">
          <div class="row" style="margin-bottom:12px;">
            <div>
              <strong>Users (${users.length} / ${res.max_users || 5})</strong>
              <div class="muted small">Admin-only user &amp; password management. Regular users cannot change their own passwords.</div>
            </div>
            <span class="spacer"></span>
            <button class="btn btn-sm btn-primary" id="createUserBtn" ${atLimit ? 'disabled' : ''}>+ Add User</button>
          </div>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>Username</th><th>Display Name</th><th>Role</th><th>Status</th><th>Last Login</th><th>Actions</th></tr></thead>
              <tbody>
                ${users.map((u) => `
                  <tr>
                    <td class="mono">${esc(u.username)}</td>
                    <td>${esc(u.display_name)}</td>
                    <td>${u.role === 'admin' ? `<span class="role-pill">ADMIN</span>` : `<span class="tag-pill">Viewer</span>`}</td>
                    <td>${u.active ? `<span style="color:var(--success)">Active</span>` : `<span style="color:var(--danger)">Disabled</span>`}</td>
                    <td class="small muted">${fmtTime(u.last_login_at)}</td>
                    <td class="row">
                      <button class="btn btn-xs" data-reset-pw="${u.id}" data-uname="${esc(u.username)}">Reset Password</button>
                      ${u.id !== state.user.id ? `<button class="btn btn-xs" data-toggle-uactive="${u.id}" data-next="${u.active ? '0' : '1'}" data-dname="${esc(u.display_name)}">${u.active ? 'Disable' : 'Enable'}</button>` : ''}
                      ${u.id !== state.user.id ? `<button class="btn btn-xs btn-danger" data-del-user="${u.id}" data-uname="${esc(u.username)}">Delete</button>` : ''}
                    </td>
                  </tr>`).join('')}
              </tbody>
            </table>
          </div>
        </div>`;

      $('#createUserBtn').addEventListener('click', () => {
        openModal(
          'Create User Account',
          `<div class="stack">
            <label>Username <input type="text" id="cuUser" placeholder="e.g. ahmed"></label>
            <label>Display Name <input type="text" id="cuDisp" placeholder="e.g. Ahmed"></label>
            <label>Password (min 4 chars) <input type="password" id="cuPass"></label>
            <label>Role
              <select id="cuRole">
                <option value="viewer">Viewer (stream, playlists, chat — read-only library)</option>
                <option value="admin">Admin (full control)</option>
              </select>
            </label>
          </div>`,
          [
            { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
            {
              label: 'Create User',
              cls: 'btn btn-primary',
              onClick: async (b, close) => {
                try {
                  await api('/api/admin/users', {
                    method: 'POST',
                    body: {
                      username: $('#cuUser', b).value.trim(),
                      display_name: $('#cuDisp', b).value.trim(),
                      password: $('#cuPass', b).value,
                      role: $('#cuRole', b).value,
                    },
                  });
                  close();
                  toast('User created');
                  renderAdminTab();
                } catch (e) { toast(e.message, true); }
              },
            },
          ]
        );
      });

      for (const b of box.querySelectorAll('[data-reset-pw]')) {
        b.addEventListener('click', () => {
          openModal(
            `Reset Password for ${b.dataset.uname}`,
            `<label>New Password (min 4 chars) <input type="password" id="resetPwIn"></label>`,
            [
              { label: 'Cancel', cls: 'btn', onClick: (_, close) => close() },
              {
                label: 'Update Password',
                cls: 'btn btn-primary',
                onClick: async (mb, close) => {
                  try {
                    await api(`/api/admin/users/${b.dataset.resetPw}/password`, { method: 'PUT', body: { password: $('#resetPwIn', mb).value } });
                    close();
                    toast('Password updated (user sessions signed out)');
                  } catch (e) { toast(e.message, true); }
                },
              },
            ]
          );
        });
      }
      for (const b of box.querySelectorAll('[data-toggle-uactive]')) {
        b.addEventListener('click', async () => {
          try {
            await api(`/api/admin/users/${b.dataset.toggleUactive}`, {
              method: 'PUT',
              body: { display_name: b.dataset.dname, active: b.dataset.next === '1' },
            });
            toast('User updated');
            renderAdminTab();
          } catch (e) { toast(e.message, true); }
        });
      }
      for (const b of box.querySelectorAll('[data-del-user]')) {
        b.addEventListener('click', async () => {
          if (!confirm(`Delete user "${b.dataset.uname}" and their playlists/progress?`)) return;
          try { await api(`/api/admin/users/${b.dataset.delUser}`, { method: 'DELETE' }); toast('User deleted'); renderAdminTab(); } catch (e) { toast(e.message, true); }
        });
      }
    } catch (err) {
      box.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  async function renderAdminChatPanel() {
    const box = $('#adminSubContent');
    try {
      const res = await api('/api/admin/chat/stats');
      const cs = res.stats || {};
      box.innerHTML = `
        <div class="panel stack">
          <div>
            <strong>Dedicated Public Chat Database (chat.db)</strong>
            <div class="muted small">Flushing runs VACUUM automatically to reclaim disk space without touching library.db.</div>
          </div>
          <div class="row muted small">
            <span>Messages: <strong>${cs.message_count || 0}</strong></span>
            <span>· Size: <strong>${fmtBytes(cs.db_size_bytes || 0)}</strong></span>
            <span>· Oldest: <strong>${fmtTime(cs.oldest_at)}</strong></span>
            <span>· Newest: <strong>${fmtTime(cs.newest_at)}</strong></span>
          </div>
          <div class="row">
            <span>Delete messages older than</span>
            <input type="number" id="flushDaysIn" value="30" min="1" style="width:80px;">
            <span>days</span>
            <button class="btn btn-sm btn-danger" id="flushDaysBtn">Flush by Age</button>
          </div>
          <div class="row">
            <span>Keep only the latest</span>
            <input type="number" id="flushKeepIn" value="100" min="0" style="width:80px;">
            <span>messages</span>
            <button class="btn btn-sm btn-danger" id="flushKeepBtn">Keep Latest N</button>
          </div>
          <div>
            <button class="btn btn-sm btn-danger" id="flushAllBtn">Clear Entire Chat History (VACUUM)</button>
          </div>
        </div>`;

      const runFlush = async (mode, value, label) => {
        if (!confirm(`Confirm: ${label}?`)) return;
        try {
          const r = await api('/api/admin/chat/flush', { method: 'POST', body: { mode, value } });
          toast(`Flushed ${r.deleted} chat message(s)`);
          renderAdminChatPanel();
        } catch (e) { toast(e.message, true); }
      };
      $('#flushDaysBtn').addEventListener('click', () => {
        const d = Number($('#flushDaysIn').value);
        runFlush('older_than_days', d, `delete chat messages older than ${d} days`);
      });
      $('#flushKeepBtn').addEventListener('click', () => {
        const k = Number($('#flushKeepIn').value);
        runFlush('keep_latest', k, `keep only the latest ${k} chat messages`);
      });
      $('#flushAllBtn').addEventListener('click', () => runFlush('clear_all', 0, 'delete ALL chat messages'));
    } catch (err) {
      box.innerHTML = `<div class="error-box">${esc(err.message)}</div>`;
    }
  }

  document.addEventListener('DOMContentLoaded', init);
})();
