(() => {
  const hosting = window.nusaHosting;
  if (!hosting) return;
  const $ = (selector) => document.querySelector(selector);
  const { post, withBusy, formatDate, isOwner } = hosting;
  const OFFSITE_STALE_HOURS = 36;
  const state = { full: null, fullAt: 0, health: null, bellTimer: undefined };

  // systemd prints e.g. "Sun 2026-01-04 02:07:31 UTC"; turn it into a Date.
  function systemdDate(value) {
    const match = /(\d{4}-\d{2}-\d{2}) (\d{2}:\d{2}:\d{2}) UTC/.exec(value || '');
    return match ? new Date(`${match[1]}T${match[2]}Z`) : null;
  }

  async function loadHealth(full = false) {
    if (full && state.full && Date.now() - state.fullAt < 30_000) return state.full;
    const result = await api(`/api/server/health${full ? '?full=1' : ''}`);
    state.health = result;
    if (full) {
      state.full = result;
      state.fullAt = Date.now();
    }
    return result;
  }

  function offsiteAgeHours(offsite) {
    if (!offsite?.last_success) return Infinity;
    return (Date.now() - new Date(offsite.last_success)) / 3_600_000;
  }

  // ---- Off-VPS backup card -------------------------------------------------
  async function renderOffsite() {
    const cards = document.querySelectorAll('[data-offsite-card]');
    if (!cards.length) return;
    let offsite;
    try {
      offsite = (await loadHealth()).offsite;
    } catch (error) {
      cards.forEach((card) => { card.querySelector('[data-offsite-badge]').textContent = error.message; });
      return;
    }
    const age = offsiteAgeHours(offsite);
    const [badgeClass, badgeText] = !offsite.configured ? ['badge-danger', 'Belum dikonfigurasi']
      : age > OFFSITE_STALE_HOURS ? ['badge-warn', 'Terlambat'] : ['badge-ok', '● Terlindungi'];
    const next = systemdDate(offsite.next_run);
    cards.forEach((card) => {
      const badge = card.querySelector('[data-offsite-badge]');
      badge.className = `badge ${badgeClass}`;
      badge.textContent = badgeText;
      card.querySelector('[data-offsite-where]').textContent = [offsite.provider, offsite.region].filter(Boolean).join(' · ');
      card.querySelector('[data-offsite-last]').textContent = offsite.last_success ? formatDate(offsite.last_success) : 'Belum pernah';
      card.querySelector('[data-offsite-next]').textContent = next ? formatDate(next.toISOString()) : '—';
    });
  }
  document.addEventListener('click', async (event) => {
    const button = event.target.closest('[data-offsite-run]');
    if (!button) return;
    if (!window.confirm('Kirim backup ke DigitalOcean Spaces sekarang? Prosesnya berjalan di latar belakang beberapa menit.')) return;
    try {
      await withBusy(button, () => post('/api/backup', {}));
      showToast('Backup dikirim. Status diperbarui setelah selesai.');
    } catch (error) {
      showToast(error.message);
    }
  });

  // ---- Notification bell ---------------------------------------------------
  const bellToggle = $('#bell-toggle');
  const bellPanel = $('#bell-panel');
  function setBell(open) {
    bellPanel.hidden = !open;
    bellToggle.setAttribute('aria-expanded', String(open));
  }

  async function collectAlerts() {
    const alerts = [];
    const [health, backup] = await Promise.all([loadHealth().catch(() => null), api('/api/backup').catch(() => null)]);
    if (health) {
      const offsite = health.offsite;
      if (!offsite?.configured) alerts.push({ level: 'danger', title: 'Backup luar VPS belum dikonfigurasi', text: 'Data hanya tersimpan di VPS ini.', page: 'site-backups' });
      else if (offsiteAgeHours(offsite) > OFFSITE_STALE_HOURS) {
        alerts.push({ level: 'warn', title: 'Backup luar VPS terlambat', text: offsite.last_success ? `Terakhir berhasil ${formatDate(offsite.last_success)}` : 'Belum pernah berhasil.', page: 'site-backups' });
      }
      (health.quota || []).forEach((item) => alerts.push({
        level: item.percent >= 95 ? 'danger' : 'warn', title: `Kuota ${item.domain} hampir penuh`, text: `Terpakai ${item.percent}% dari batas paket.`, site: item.site,
      }));
    }
    if (backup?.active_state === 'failed' || (backup?.result && !['success', ''].includes(backup.result))) {
      alerts.push({ level: 'danger', title: 'Backup server terakhir gagal', text: 'Buka log server → Backup luar VPS.', page: 'server-logs', kind: 'backup' });
    }
    hosting.state.sites.forEach((site) => {
      if (!site.has_certificate || !site.cert_expires || site.cert_expires.startsWith('0001-')) return;
      const days = Math.floor((new Date(site.cert_expires) - Date.now()) / 86_400_000);
      if (days < 14) alerts.push({ level: days < 0 ? 'danger' : 'warn', title: days < 0 ? `SSL ${site.domain} kedaluwarsa` : `SSL ${site.domain} habis ${days} hari lagi`, text: 'Perpanjangan otomatis mungkin gagal. Periksa DNS lalu terbitkan ulang.', site: site.name, tab: 'ssl' });
    });
    return alerts;
  }

  async function refreshBell() {
    if (!isOwner() || !bellToggle) return;
    const alerts = await collectAlerts();
    state.alerts = alerts;
    const count = $('#bell-count');
    count.hidden = !alerts.length;
    count.textContent = alerts.length > 9 ? '9+' : String(alerts.length);
    count.classList.toggle('is-danger', alerts.some((alert) => alert.level === 'danger'));
    bellToggle.setAttribute('aria-label', alerts.length ? `Notifikasi (${alerts.length})` : 'Notifikasi');
    $('#bell-list').innerHTML = alerts.length ? alerts.map((alert, index) => `<button type="button" class="bell-item is-${alert.level}" data-alert="${index}">
        <span class="bell-dot" aria-hidden="true"></span><span><strong>${escapeHtml(alert.title)}</strong><small>${escapeHtml(alert.text)}</small></span></button>`).join('')
      : '<p class="bell-empty">✓ Semua aman. Tidak ada yang perlu ditindaklanjuti.</p>';
  }

  bellToggle?.addEventListener('click', (event) => {
    event.stopPropagation();
    const open = bellPanel.hidden;
    setBell(open);
    if (open) refreshBell();
  });
  bellPanel?.addEventListener('click', (event) => {
    const item = event.target.closest('[data-alert]');
    const alert = item && state.alerts?.[Number(item.dataset.alert)];
    if (!alert) return;
    setBell(false);
    if (alert.site) hosting.openDetail(alert.site, alert.tab || 'overview');
    else {
      navigate(alert.page);
      if (alert.kind) {
        $('#server-log-kind').value = alert.kind;
        loadServerLog();
      }
    }
  });
  document.addEventListener('click', (event) => {
    if (bellPanel && !bellPanel.hidden && !event.target.closest('.bell-menu')) setBell(false);
  });
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && bellPanel && !bellPanel.hidden) {
      setBell(false);
      bellToggle.focus();
    }
  });
  document.addEventListener('nusa:sites', () => {
    if (!isOwner()) return;
    if (!state.bellStarted) {
      state.bellStarted = true;
      state.bellTimer = window.setInterval(() => { if (!document.hidden) refreshBell(); }, 5 * 60_000);
    }
    refreshBell();
  });

  // ---- Server logs ---------------------------------------------------------
  async function loadServerLog(button) {
    const output = $('#server-log-output');
    output.textContent = 'Memuat…';
    try {
      const result = await withBusy(button, () => api(`/api/server/logs?kind=${encodeURIComponent($('#server-log-kind').value)}`));
      output.textContent = result.text || 'Log kosong.';
      output.scrollTop = output.scrollHeight;
    } catch (error) {
      output.textContent = error.message;
    }
  }
  $('#server-log-refresh').addEventListener('click', (event) => loadServerLog(event.target));
  $('#server-log-kind').addEventListener('change', () => loadServerLog());

  // ---- MariaDB -------------------------------------------------------------
  async function loadMariaDB(force) {
    if (force) state.fullAt = 0;
    const stats = $('#mariadb-stats');
    const rows = $('#mariadb-rows');
    try {
      const db = (await loadHealth(true)).mariadb || {};
      if (db.error) throw new Error(db.error);
      stats.innerHTML = `<div class="stat"><span>Versi</span><strong>${escapeHtml(db.version || '—')}</strong></div>
        <div class="stat"><span>Aktif sejak</span><strong>${formatUptime(db.uptime_seconds || 0)}</strong></div>
        <div class="stat"><span>Koneksi</span><strong>${db.threads_connected} / ${db.max_connections}</strong></div>
        <div class="stat"><span>Query lambat</span><strong>${(db.slow_queries || 0).toLocaleString(LOCALE)}</strong></div>`;
      rows.innerHTML = (db.databases || []).length ? db.databases.map((item) => `<tr>
        <td><code>${escapeHtml(item.name)}</code></td>
        <td>${item.site ? `<button class="text-link" type="button" data-manage="${escapeHtml(item.site)}" data-open-tab="db">${escapeHtml(item.domain || item.site)}</button>` : '<span class="muted-text">Tidak terhubung ke website</span>'}</td>
        <td>${item.tables}</td><td>${humanBytes(item.bytes)}</td></tr>`).join('')
        : '<tr><td class="empty-row" colspan="4">Belum ada database.</td></tr>';
    } catch (error) {
      stats.innerHTML = `<div class="stat"><span>Status</span><strong>${escapeHtml(error.message)}</strong></div>`;
      rows.innerHTML = '';
    }
  }
  $('#mariadb-refresh').addEventListener('click', () => loadMariaDB(true));

  // ---- SSH -----------------------------------------------------------------
  function verdict(level, text) {
    const cls = { ok: 'badge-ok', warn: 'badge-warn', danger: 'badge-danger' }[level];
    return `<span class="badge ${cls}">${level === 'ok' ? '✓ ' : ''}${escapeHtml(text)}</span>`;
  }
  async function loadSSH(force) {
    if (force) state.fullAt = 0;
    const rows = $('#ssh-rows');
    try {
      const ssh = (await loadHealth(true)).ssh || {};
      if (ssh.error) throw new Error(ssh.error);
      const root = ssh.permit_root_login;
      const items = [
        ['Port', (ssh.ports || []).join(', ') || '—', verdict('ok', 'Normal')],
        ['Login root (PermitRootLogin)', root, root === 'no' ? verdict('ok', 'Root tidak bisa login')
          : ['without-password', 'prohibit-password'].includes(root) ? verdict('ok', 'Root hanya dengan kunci') : verdict('danger', 'Root bisa login dengan kata sandi')],
        ['Login dengan kata sandi', ssh.password_authentication ? 'ya' : 'tidak', ssh.password_authentication ? verdict('danger', 'Rawan ditebak') : verdict('ok', 'Hanya kunci SSH')],
        ['Keyboard-interactive', ssh.kbd_interactive_authentication ? 'ya' : 'tidak', ssh.kbd_interactive_authentication ? verdict('warn', 'Sebaiknya dimatikan') : verdict('ok', 'Mati')],
        ['Login dengan kunci SSH', ssh.pubkey_authentication ? 'ya' : 'tidak', ssh.pubkey_authentication ? verdict('ok', 'Aktif') : verdict('warn', 'Mati')],
        ['Batas percobaan login', String(ssh.max_auth_tries || '—'), ssh.max_auth_tries && ssh.max_auth_tries <= 6 ? verdict('ok', 'Wajar') : verdict('warn', 'Terlalu longgar')],
        ['Fail2ban (blokir IP penyerang)', ssh.fail2ban_active ? `aktif · ${ssh.fail2ban_banned} IP diblokir sekarang · ${ssh.fail2ban_total_banned} total` : 'tidak aktif',
          ssh.fail2ban_active ? verdict('ok', 'Melindungi') : verdict('warn', 'Tidak melindungi')],
      ];
      rows.innerHTML = items.map(([name, value, mark]) => `<tr><td>${escapeHtml(name)}</td><td class="mono-cell">${escapeHtml(value)}</td><td>${mark}</td></tr>`).join('');
    } catch (error) {
      rows.innerHTML = `<tr><td class="empty-row" colspan="3">${escapeHtml(error.message)}</td></tr>`;
    }
  }
  $('#ssh-refresh').addEventListener('click', () => loadSSH(true));

  // ---- Version -------------------------------------------------------------
  function versionLabel(commit) {
    if (!commit) return '—';
    const sha = commit.sha ? commit.sha.slice(0, 7) : '';
    return commit.version ? `v${commit.version} · ${sha}` : sha;
  }

  const VERSION_STATES = {
    current: ['badge-ok', 'Terbaru', 'Panel sudah memakai versi terbaru.'],
    update: ['badge-warn', 'Ada pembaruan', 'Versi yang lebih baru tersedia di GitHub. Pasang dengan salah satu cara di bawah.'],
    ahead: ['badge-muted', 'Lebih baru dari GitHub', 'Versi yang berjalan lebih baru dari GitHub (belum di-push).'],
    diverged: ['badge-warn', 'Berbeda', 'Versi yang berjalan dan GitHub punya perubahan masing-masing.'],
    unknown: ['badge-muted', 'Tidak dapat dibandingkan', ''],
    private: ['badge-warn', 'Perlu token', ''],
    error: ['badge-danger', 'Gagal memeriksa', ''],
  };

  function renderLatest(info) {
    const box = $('#version-latest');
    const [badge, label, text] = VERSION_STATES[info.state] || VERSION_STATES.error;
    const message = info.message || text;
    let html = `<div class="version-status"><span class="badge ${badge}">${escapeHtml(label)}</span><span>${escapeHtml(message)}</span></div>`;
    if (info.state === 'update') html += `<p class="version-count">${info.behind} pembaruan belum terpasang</p>`;
    if (info.modified) html += '<p class="field-hint">Biner dibuat dari kode yang belum di-commit, jadi perbandingan bisa kurang tepat.</p>';
    if (info.latest) {
      html += `<div class="settings-values"><div><span>Terpasang</span><strong>${escapeHtml(versionLabel(info.running))}</strong></div>
        <div><span>Terbaru di GitHub</span><strong>${escapeHtml(versionLabel(info.latest))}</strong></div>
        <div><span>Tanggal versi terbaru</span><strong>${formatDate(info.latest.date)}</strong></div>
        <div><span>Diperiksa</span><strong>${formatDate(info.checked_at)}</strong></div></div>`;
    }
    if (info.commits?.length) {
      html += '<h3 class="version-commits-title">Perubahan yang belum terpasang</h3><ul class="version-commits">'
        + info.commits.map((commit) => `<li><code>${escapeHtml(commit.sha.slice(0, 7))}</code><span>${escapeHtml(commit.title)}</span><small>${formatDate(commit.date)}</small></li>`).join('')
        + '</ul>';
    }
    if (info.state === 'private') html += '<button class="button button-primary" type="button" data-open-token>Tambahkan token</button>';
    box.innerHTML = html;
    $('#version-token-summary').textContent = info.token ? 'Token tersimpan. Buka untuk mengganti atau menghapus.' : 'Diperlukan karena repositori privat';
    $('#version-token-delete').hidden = !info.token;
  }

  async function loadLatest(refresh = false) {
    const button = $('#version-check');
    await withBusy(button, async () => {
      if (refresh) $('#version-latest').innerHTML = '<p class="field-hint">Memeriksa…</p>';
      try {
        renderLatest(await api(`/api/version/latest${refresh ? '?refresh=1' : ''}`));
      } catch (error) {
        renderLatest({ state: 'error', message: error.message });
      }
    });
  }

  async function loadVersion() {
    const values = $('#version-values');
    const shown = document.querySelector('.footer-version')?.textContent.split(' ')[0] || '—';
    loadLatest();
    try {
      const info = await api('/api/version');
      const commit = info.commit ? info.commit.slice(0, 12) : 'tidak diketahui';
      values.innerHTML = `<div><span>Versi tampilan</span><strong>${escapeHtml(shown)}</strong></div>
        <div><span>Commit</span><strong><code>${escapeHtml(commit)}</code>${info.modified ? ' <span class="badge badge-warn">ada perubahan lokal</span>' : ''}</strong></div>
        <div><span>Waktu commit</span><strong>${info.built ? formatDate(info.built) : '—'}</strong></div>
        <div><span>Go</span><strong>${escapeHtml(info.go || '—')}</strong></div>
        <div><span>Repositori</span><strong><code>${escapeHtml(info.repo || '—')}</code></strong></div>`;
    } catch (error) {
      values.innerHTML = `<div><span>Status</span><strong>${escapeHtml(error.message)}</strong></div>`;
    }
  }

  $('#version-check').addEventListener('click', () => loadLatest(true));
  $('#version-latest').addEventListener('click', (event) => {
    if (!event.target.closest('[data-open-token]')) return;
    const details = $('#version-token-details');
    details.open = true;
    details.scrollIntoView({ behavior: 'smooth', block: 'start' });
    $('#version-token').focus({ preventScroll: true });
  });
  $('#version-token-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const form = event.currentTarget;
    await withBusy(form.querySelector('button[type="submit"]'), async () => {
      try {
        await post('/api/version/token', { token: $('#version-token').value.trim(), password: $('#version-token-password').value });
        form.reset();
        $('#version-token-details').open = false;
        showToast('Token GitHub tersimpan.');
        await loadLatest();
      } catch (error) {
        $('#version-token-password').value = '';
        showToast(error.message);
      }
    });
  });
  $('#version-token-delete').addEventListener('click', async (event) => {
    const password = $('#version-token-password').value;
    if (!password) {
      showToast('Isi kata sandi panel untuk menghapus token.');
      $('#version-token-password').focus();
      return;
    }
    if (!window.confirm('Hapus token GitHub dari VPS? Panel tidak akan bisa memeriksa versi terbaru.')) return;
    await withBusy(event.currentTarget, async () => {
      try {
        await api('/api/version/token', { method: 'DELETE', body: JSON.stringify({ password }) });
        $('#version-token-form').reset();
        showToast('Token GitHub dihapus.');
        await loadLatest();
      } catch (error) {
        showToast(error.message);
      }
    });
  });

  document.addEventListener('nusa:page', (event) => {
    if (!isOwner()) return;
    const page = event.detail;
    if (page === 'site-backups' || page === 'restore') renderOffsite();
    if (page === 'server-logs') loadServerLog();
    if (page === 'mariadb') loadMariaDB();
    if (page === 'ssh') loadSSH();
    if (page === 'version') loadVersion();
  });
})();
