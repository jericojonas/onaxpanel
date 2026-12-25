(() => {
  const state = {
    session: null,
    sites: [],
    filesSite: '',
    filesPath: 'public',
    detailSite: '',
  };
  const $ = (selector) => document.querySelector(selector);
  const isOwner = () => state.session?.role !== 'member';

  function formatDate(value) {
    if (!value || value.startsWith('0001-')) return '—';
    return new Intl.DateTimeFormat('id-ID', { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value));
  }

  function setError(element, message) {
    element.textContent = message || '';
    element.hidden = !message;
  }

  async function post(path, body) {
    return api(path, { method: 'POST', body: JSON.stringify(body) });
  }

  async function withBusy(button, action) {
    if (button) button.disabled = true;
    try {
      return await action();
    } finally {
      if (button) button.disabled = false;
    }
  }

  function siteByName(name) {
    return state.sites.find((site) => site.name === name);
  }

  function siteOptions(select, selected) {
    select.innerHTML = state.sites.map((site) =>
      `<option value="${escapeHtml(site.name)}"${site.name === selected ? ' selected' : ''}>${escapeHtml(site.domain)}</option>`).join('');
  }

  async function loadSites() {
    try {
      const result = await api('/api/sites');
      state.sites = result.sites;
    } catch (error) {
      state.sites = [];
      $('#managed-subtitle').textContent = error.message;
      return;
    }
    $('#managed-subtitle').textContent = state.sites.length
      ? `${state.sites.length} website. Klik Kelola untuk SSL, database, dan SFTP.`
      : 'Belum ada website.';
    renderManagedSites();
    renderDatabaseRows();
    renderSSLRows();
    renderSftpAccounts();
    if (!state.filesSite || !siteByName(state.filesSite)) {
      state.filesSite = state.sites[0]?.name || '';
      state.filesPath = 'public';
    }
    siteOptions($('#files-site'), state.filesSite);
    siteOptions($('#restore-site'), $('#restore-site').value);
    if (state.detailSite) renderDetail();
    document.dispatchEvent(new CustomEvent('nusa:sites', { detail: state.sites }));
  }

  function renderManagedSites() {
    const empty = isOwner() ? 'Belum ada website. Klik <strong>+ Tambah website</strong> untuk memulai.' : 'Belum ada website yang ditugaskan kepada Anda.';
    $('#managed-sites').innerHTML = state.sites.length ? state.sites.map((site) => `<tr>
      <td><strong>${escapeHtml(site.domain)}</strong>${site.aliases.length || site.subdomains?.length ? `<small class="cell-sub">+ ${escapeHtml([...site.aliases, ...(site.subdomains || []).map((sub) => sub.host)].join(', '))}</small>` : ''}</td>
      <td>${site.php ? `PHP ${escapeHtml(site.php_version || '')}` : 'HTML statis'}</td>
      <td>${escapeHtml(site.package || 'default')}</td>
      <td>${sslPill(site)}</td>
      <td>${site.suspended ? '<span class="status-pill state-offline">Ditangguhkan</span>' : '<span class="status-pill">Aktif</span>'}</td>
      <td class="row-actions"><button class="button button-primary" type="button" data-manage="${escapeHtml(site.name)}">Kelola</button><button class="button button-secondary" type="button" data-browse="${escapeHtml(site.name)}">File</button><button class="button button-secondary" type="button" data-manage="${escapeHtml(site.name)}" data-open-tab="ssl">SSL</button>${isOwner() ? `<button class="button button-secondary" type="button" data-suspend="${escapeHtml(site.name)}">${site.suspended ? 'Aktifkan' : 'Tangguhkan'}</button>` : ''}<a class="button button-secondary" href="${site.has_certificate ? 'https' : 'http'}://${escapeHtml(site.domain)}/" target="_blank" rel="noopener noreferrer" title="Kunjungi website" aria-label="Kunjungi ${escapeHtml(site.domain)}">↗</a>${isOwner() ? `<button class="button button-danger" type="button" data-manage="${escapeHtml(site.name)}" data-open-tab="delete" aria-label="Hapus ${escapeHtml(site.domain)}">Hapus</button>` : ''}</td>
    </tr>`).join('') : `<tr><td class="empty-row" colspan="6">${empty}</td></tr>`;
  }

  function renderDatabaseRows() {
    $('#database-rows').innerHTML = state.sites.length ? state.sites.map((site) => `<tr>
      <td>${escapeHtml(site.domain)}</td>
      <td>${site.database ? `<code>${escapeHtml(site.database)}</code>` : '—'}</td>
      <td>${site.database ? `<code>${escapeHtml(site.name)}</code>` : '—'}</td>
      <td class="row-actions">${site.database
    ? `<button class="button button-secondary" type="button" data-db-export="${escapeHtml(site.name)}">Ekspor</button>`
    : `<button class="button button-secondary" type="button" data-db-create="${escapeHtml(site.name)}">Buat database</button>`}</td>
    </tr>`).join('') : '<tr><td class="empty-row" colspan="4">Belum ada website terkelola.</td></tr>';
  }

  function renderSSLRows() {
    $('#ssl-rows').innerHTML = state.sites.length ? state.sites.map((site) => `<tr>
      <td>${escapeHtml([site.domain, ...site.aliases].join(', '))}</td>
      <td>${sslPill(site)}${site.has_certificate && site.https_redirect ? '<small class="cell-sub">redirect HTTPS aktif</small>' : ''}</td>
      <td>${formatDate(site.cert_expires)}</td>
      <td class="row-actions"><button class="button button-secondary" type="button" data-manage="${escapeHtml(site.name)}">Terbitkan / perbarui</button></td>
    </tr>`).join('') : '<tr><td class="empty-row" colspan="4">Belum ada website terkelola.</td></tr>';
  }

  function sslDaysLeft(site) {
    if (!site.has_certificate || !site.cert_expires || site.cert_expires.startsWith('0001-')) return null;
    return Math.floor((new Date(site.cert_expires) - Date.now()) / 86_400_000);
  }

  function sslText(site) {
    const days = sslDaysLeft(site);
    if (days === null) return 'Belum ada';
    if (days < 0) return 'Kedaluwarsa';
    return `Berlaku ${days} hari lagi`;
  }

  function sslPill(site) {
    const days = sslDaysLeft(site);
    return `<span class="status-pill ${days === null || days < 14 ? 'state-offline' : ''}">${escapeHtml(sslText(site))}</span>`;
  }

  function renderSftpAccounts() {
    $('#sftp-account-rows').innerHTML = state.sites.length ? state.sites.map((site) => `<tr>
      <td>${escapeHtml(site.domain)}</td>
      <td><code>${escapeHtml(site.sftp_user || site.name)}</code></td>
      <td>${site.sftp_key_fingerprint ? `<code>${escapeHtml(site.sftp_key_fingerprint)}</code>` : '<span class="status-pill state-offline">Belum ada kunci</span>'}</td>
      <td class="row-actions"><button class="button button-secondary" type="button" data-manage="${escapeHtml(site.name)}" data-open-tab="sftp">Kelola kunci</button></td>
    </tr>`).join('') : '<tr><td class="empty-row" colspan="4">Belum ada website terkelola.</td></tr>';
  }

  async function renderDetail() {
    const site = siteByName(state.detailSite);
    if (!site) {
      closeDetail();
      return;
    }
    $('#site-list-view').hidden = true;
    $('#site-detail').hidden = false;
    $('#site-detail-title').textContent = site.domain;
    $('#site-detail-subtitle').textContent = `${site.php ? `PHP ${site.php_version}` : 'HTML statis'} · paket ${site.package} · akun ${site.name}${site.suspended ? ' · DITANGGUHKAN' : ''}`;
    document.dispatchEvent(new CustomEvent('nusa:detail', { detail: site }));
    $('#db-detail').innerHTML = site.database
      ? `Database <code>${escapeHtml(site.database)}</code>, pengguna <code>${escapeHtml(site.name)}</code>, host <code>localhost</code> (tanpa kata sandi).`
      : 'Belum ada database.';
    $('#db-create').disabled = Boolean(site.database);
    $('#db-export').disabled = !site.database;
    $('#sftp-detail').innerHTML = `Host: IP WireGuard VPS · port 22 · pengguna <code>${escapeHtml(site.sftp_user)}</code> · hanya kunci SSH.${site.sftp_key_fingerprint ? `<br>Kunci aktif: <code>${escapeHtml(site.sftp_key_fingerprint)}</code>` : '<br>Belum ada kunci.'}`;
    const values = $('#site-detail-values');
    values.innerHTML = '<div class="stat"><span>Disk</span><strong>Memuat…</strong></div>';
    try {
      const status = await api(`/api/sites/status?site=${encodeURIComponent(site.name)}`);
      if (state.detailSite !== site.name) return;
      const phpState = status.php_state === 'active' ? 'Berjalan' : (status.php_state || '—');
      values.innerHTML = `<div class="stat"><span>Disk</span><strong>${humanBytes(status.used_bytes)} / ${humanBytes(status.limit_bytes)}</strong></div>
        <div class="stat"><span>File</span><strong>${status.used_inodes.toLocaleString('id-ID')} / ${status.limit_inodes.toLocaleString('id-ID')}</strong></div>
        <div class="stat"><span>SSL</span><strong>${escapeHtml(sslText(site))}</strong></div>
        <div class="stat"><span>PHP</span><strong>${site.php ? escapeHtml(phpState) : 'Tidak dipakai'}</strong></div>`;
    } catch (error) {
      values.innerHTML = `<div class="stat"><span>Status</span><strong>${escapeHtml(error.message)}</strong></div>`;
    }
  }

  function showTab(name) {
    document.querySelectorAll('#site-detail .tab').forEach((tab) => tab.classList.toggle('active', tab.dataset.tab === name));
    document.querySelectorAll('#site-detail [data-tab-panel]').forEach((panel) => { panel.hidden = panel.dataset.tabPanel !== name; });
    setError($('#site-detail-error'), '');
    document.dispatchEvent(new CustomEvent('nusa:tab', { detail: { tab: name, site: state.detailSite } }));
  }

  function openDetail(name, tab = 'overview') {
    state.detailSite = name;
    $('#sftp-key-form').reset();
    state.openingDetail = true;
    navigate('websites');
    state.openingDetail = false;
    showTab(document.querySelector(`#site-detail .tab[data-tab="${tab}"]:not([hidden])`) ? tab : 'overview');
    renderDetail();
    window.scrollTo?.({ top: 0 });
  }

  function closeDetail() {
    state.detailSite = '';
    $('#site-detail').hidden = true;
    $('#site-list-view').hidden = false;
  }

  function toggleCreate(open) {
    $('#site-create-panel').hidden = !open;
    setError($('#site-create-error'), '');
    if (open) $('#site-domain').focus();
  }

  async function detailAction(button, action, success) {
    setError($('#site-detail-error'), '');
    try {
      await withBusy(button, action);
      if (success) showToast(success);
      await loadSites();
    } catch (error) {
      setError($('#site-detail-error'), error.message);
      showToast(error.message);
    }
  }

  async function createDatabase(name, button) {
    const result = await withBusy(button, () => post('/api/databases', { action: 'create', site: name }));
    showToast(`Database ${result.database} dibuat. Pengguna ${result.user}, host localhost.`);
    await loadSites();
  }

  async function exportDatabase(name, button) {
    const result = await withBusy(button, () => post('/api/databases', { action: 'export', site: name }));
    showToast(`Ekspor tersimpan di ${result.path}`);
  }

  // File manager
  function joinPath(base, name) {
    return `${base.replace(/\/+$/, '')}/${name}`;
  }

  async function loadFiles() {
    const rows = $('#files-rows');
    $('#files-path').textContent = state.filesSite ? `${siteByName(state.filesSite)?.domain || ''}: /${state.filesPath}` : '—';
    if (!state.filesSite) {
      rows.innerHTML = '<tr><td class="empty-row" colspan="4">Belum ada website yang dapat Anda kelola.</td></tr>';
      return;
    }
    rows.innerHTML = '<tr><td class="empty-row" colspan="4">Memuat…</td></tr>';
    try {
      const result = await api(`/api/files?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(state.filesPath)}`);
      const entries = result.entries.sort((a, b) => (a.type === 'dir') === (b.type === 'dir') ? a.name.localeCompare(b.name) : a.type === 'dir' ? -1 : 1);
      rows.innerHTML = entries.length ? entries.map((entry) => {
        const name = escapeHtml(entry.name);
        const actions = [];
        if (entry.type === 'file') {
          actions.push(`<a class="button button-secondary" href="/api/files/download?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(joinPath(state.filesPath, entry.name))}" download>Unduh</a>`);
          if (/\.zip$/i.test(entry.name)) actions.push(`<button class="button button-secondary" type="button" data-file-action="extract" data-name="${name}">Ekstrak</button>`);
          if (/\.sql$/i.test(entry.name)) actions.push(`<button class="button button-secondary" type="button" data-file-action="import" data-name="${name}">Impor DB</button>`);
        }
        actions.push(`<button class="button button-secondary" type="button" data-file-action="rename" data-name="${name}">Ganti nama</button>`);
        actions.push(`<button class="button button-danger" type="button" data-file-action="delete" data-name="${name}">Hapus</button>`);
        return `<tr>
          <td>${entry.type === 'dir' ? `<button class="link-button" type="button" data-open-dir="${name}">▸ ${name}/</button>` : `${entry.type === 'symlink' ? '↪ ' : ''}${name}`}</td>
          <td>${entry.type === 'file' ? humanBytes(entry.size) : '—'}</td>
          <td>${formatDate(entry.modified)}</td>
          <td class="row-actions">${actions.join('')}</td>
        </tr>`;
      }).join('') : '<tr><td class="empty-row" colspan="4">Folder kosong.</td></tr>';
    } catch (error) {
      rows.innerHTML = `<tr><td class="empty-row" colspan="4">${escapeHtml(error.message)}</td></tr>`;
    }
  }

  async function fileAction(action, name, button) {
    const path = joinPath(state.filesPath, name);
    try {
      if (action === 'delete') {
        if (!window.confirm(`Hapus ${path}? Tindakan ini tidak dapat dibatalkan.`)) return;
        await withBusy(button, () => post('/api/files', { action: 'delete', site: state.filesSite, path }));
        showToast('Dihapus.');
      } else if (action === 'rename') {
        const target = window.prompt('Nama atau path baru (relatif terhadap folder ini):', name);
        if (!target || target === name) return;
        const newPath = target.startsWith('public/') || target.startsWith('private/') ? target : joinPath(state.filesPath, target);
        await withBusy(button, () => post('/api/files', { action: 'rename', site: state.filesSite, path, new_path: newPath }));
        showToast('Nama diganti.');
      } else if (action === 'extract') {
        const result = await withBusy(button, () => post('/api/files', { action: 'extract', site: state.filesSite, path }));
        showToast(`${result?.files ?? 0} file diekstrak.`);
      } else if (action === 'import') {
        if (!window.confirm(`Impor ${path} ke database website? Data dengan nama tabel yang sama akan ditimpa.`)) return;
        await withBusy(button, () => post('/api/databases', { action: 'import', site: state.filesSite, path }));
        showToast('Database berhasil diimpor.');
      }
      await loadFiles();
    } catch (error) {
      showToast(error.message);
    }
  }

  function uploadFile(file, path) {
    return new Promise((resolve, reject) => {
      const request = new XMLHttpRequest();
      request.open('POST', `/api/files/upload?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(path)}`);
      request.setRequestHeader('Content-Type', 'application/octet-stream');
      request.upload.onprogress = (event) => {
        if (event.lengthComputable) $('#files-progress').value = Math.round((event.loaded / event.total) * 100);
      };
      request.onload = () => {
        if (request.status === 204) return resolve();
        let message = 'Unggahan gagal.';
        try { message = JSON.parse(request.responseText).error || message; } catch { /* keep default */ }
        reject(new Error(message));
      };
      request.onerror = () => reject(new Error('Koneksi terputus saat mengunggah.'));
      request.send(file);
    });
  }

  // Restore
  async function loadSnapshots() {
    const select = $('#restore-snapshot');
    select.innerHTML = '<option value="">Memuat…</option>';
    try {
      const result = await api('/api/restore/snapshots');
      select.innerHTML = result.snapshots.length ? result.snapshots.map((snapshot) =>
        `<option value="${escapeHtml(snapshot.id)}">${escapeHtml(formatDate(snapshot.time))} · ${escapeHtml(snapshot.id)}</option>`).join('')
        : '<option value="">Belum ada snapshot</option>';
    } catch (error) {
      select.innerHTML = '<option value="">Gagal memuat</option>';
      setError($('#restore-error'), error.message);
    }
  }

  // Team
  function renderTeamSites(selected = []) {
    $('#team-sites').innerHTML = '<legend class="field-label">Website yang boleh dikelola</legend>' + (state.sites.length ? state.sites.map((site) =>
      `<label class="check-label"><input type="checkbox" name="sites" value="${escapeHtml(site.name)}"${selected.includes(site.name) ? ' checked' : ''}> ${escapeHtml(site.domain)}</label>`).join('')
      : '<p class="field-hint">Buat website terlebih dahulu.</p>');
  }

  function showCredentials(credentials) {
    $('#team-credentials').hidden = false;
    $('#cred-username').textContent = credentials.username;
    $('#cred-password').textContent = credentials.password;
    $('#cred-secret').textContent = credentials.mfa_secret;
    $('#cred-qr').src = `data:image/png;base64,${credentials.qr_png}`;
  }

  async function loadTeam() {
    renderTeamSites();
    try {
      const result = await api('/api/users');
      const domain = (name) => siteByName(name)?.domain || name;
      $('#team-rows').innerHTML = result.users.length ? result.users.map((user) => `<tr>
        <td><strong>${escapeHtml(user.username)}</strong><small class="cell-sub">dibuat ${formatDate(user.created_at)}</small></td>
        <td>${user.sites.length ? user.sites.map((name) => escapeHtml(domain(name))).join(', ') : '—'}</td>
        <td>${user.disabled ? '<span class="status-pill state-offline">Nonaktif</span>' : '<span class="status-pill">Aktif</span>'}</td>
        <td class="row-actions">
          <button class="button button-secondary" type="button" data-team="access" data-user="${escapeHtml(user.username)}" data-sites="${escapeHtml(user.sites.join(' '))}" data-disabled="${user.disabled}">Ubah akses</button>
          <button class="button button-secondary" type="button" data-team="toggle" data-user="${escapeHtml(user.username)}" data-sites="${escapeHtml(user.sites.join(' '))}" data-disabled="${user.disabled}">${user.disabled ? 'Aktifkan' : 'Nonaktifkan'}</button>
          <button class="button button-secondary" type="button" data-team="reset" data-user="${escapeHtml(user.username)}">Reset kredensial</button>
          <button class="button button-danger" type="button" data-team="delete" data-user="${escapeHtml(user.username)}">Hapus</button>
        </td></tr>`).join('') : '<tr><td class="empty-row" colspan="4">Belum ada anggota tim.</td></tr>';
    } catch (error) {
      $('#team-rows').innerHTML = `<tr><td class="empty-row" colspan="4">${escapeHtml(error.message)}</td></tr>`;
    }
  }

  async function loadAudit() {
    try {
      const result = await api('/api/audit');
      $('#audit-rows').innerHTML = result.entries.length ? result.entries.map((entry) => `<tr>
        <td>${formatDate(entry.time)}</td><td>${escapeHtml(entry.actor)}</td><td>${escapeHtml(entry.ip)}</td>
        <td><code>${escapeHtml(entry.action)}</code></td><td>${escapeHtml(entry.target || '—')}</td>
        <td><span class="status-pill ${entry.outcome === 'ok' ? '' : 'state-offline'}">${escapeHtml(entry.outcome)}</span></td></tr>`).join('')
        : '<tr><td class="empty-row" colspan="6">Belum ada catatan.</td></tr>';
    } catch (error) {
      $('#audit-rows').innerHTML = `<tr><td class="empty-row" colspan="6">${escapeHtml(error.message)}</td></tr>`;
    }
  }

  function onSession(session) {
    state.session = session;
    const owner = session.role !== 'member';
    document.querySelectorAll('[data-owner-only]').forEach((element) => { element.hidden = !owner; });
    $('#profile-name').textContent = session.username;
    $('#profile-avatar').textContent = session.username.slice(0, 2).toUpperCase();
    $('#dashboard-greeting').textContent = `Selamat datang, ${owner ? 'Administrator' : session.username}`;
    $('#profile-role').textContent = owner ? 'Owner' : 'Anggota tim';
    $('#settings-role').textContent = owner ? 'Owner' : 'Anggota tim';
    if (session.hosting) loadSites();
  }

  function onNavigate(page) {
    if (!state.session) return;
    if (!isOwner() && ['domains', 'services', 'restore', 'team', 'audit', 'admin-ips', 'packages', 'processes', 'php', 'hub-backups', 'hub-server', 'site-backups'].includes(page)) {
      navigate('websites');
      return;
    }
    if (page === 'files') loadSites().then(loadFiles);
    if (page === 'websites' && !state.openingDetail) closeDetail();
    if (['dashboard', 'websites', 'databases', 'ssl', 'sftp-accounts', 'site-backups'].includes(page)) loadSites();
    if (page === 'restore') loadSites().then(loadSnapshots);
    if (page === 'team') loadSites().then(loadTeam);
    if (page === 'audit') loadAudit();
    if (page === 'admin-ips') loadAdminIPs();
    document.dispatchEvent(new CustomEvent('nusa:page', { detail: page }));
  }

  window.nusaHosting = {
    onSession, onNavigate, state, openCreate: () => toggleCreate(true),
    loadSites, siteByName, post, withBusy, formatDate, setError, openDetail, isOwner, sslText,
  };

  $('#managed-refresh').addEventListener('click', loadSites);
  $('#site-create-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const form = event.target;
    setError($('#site-create-error'), '');
    const button = form.querySelector('button[type="submit"]');
    try {
      const site = await withBusy(button, () => post('/api/sites', {
        domain: $('#site-domain').value.trim(),
        aliases: $('#site-aliases').value.split(/[\s,]+/).filter(Boolean),
        php: $('#site-php').checked,
        package: $('#site-package').value,
        php_version: $('#site-php-version').value,
      }));
      form.reset();
      $('#site-php').checked = true;
      toggleCreate(false);
      showToast(`Website ${site.domain} dibuat.`);
      await loadSites();
      openDetail(site.name);
    } catch (error) {
      setError($('#site-create-error'), error.message);
    }
  });

  document.addEventListener('click', async (event) => {
    const target = event.target.closest('button');
    if (!target) return;
    if (target.dataset.manage) openDetail(target.dataset.manage, target.dataset.openTab);
    if (target.dataset.browse) {
      state.filesSite = target.dataset.browse;
      state.filesPath = 'public';
      navigate('files');
    }
    if (target.dataset.dbCreate) {
      try { await createDatabase(target.dataset.dbCreate, target); } catch (error) { showToast(error.message); }
    }
    if (target.dataset.dbExport) {
      try { await exportDatabase(target.dataset.dbExport, target); } catch (error) { showToast(error.message); }
    }
    if (target.dataset.openDir) {
      state.filesPath = joinPath(state.filesPath, target.dataset.openDir);
      loadFiles();
    }
    if (target.dataset.fileAction) fileAction(target.dataset.fileAction, target.dataset.name, target);
    if (target.dataset.team) teamAction(target);
  });

  $('#site-detail-close').addEventListener('click', closeDetail);
  $('#site-detail-files').addEventListener('click', () => {
    state.filesSite = state.detailSite;
    state.filesPath = 'public';
    navigate('files');
  });
  document.querySelectorAll('#site-detail .tab').forEach((tab) => tab.addEventListener('click', () => showTab(tab.dataset.tab)));
  $('#site-create-toggle').addEventListener('click', () => toggleCreate($('#site-create-panel').hidden));
  $('#site-create-cancel').addEventListener('click', () => toggleCreate(false));
  $('#ssl-issue-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const form = new FormData(event.target);
    const dryRun = form.get('dry_run') === 'on';
    detailAction(event.target.querySelector('button'), async () => {
      const result = await post('/api/ssl/issue', { site: state.detailSite, dry_run: dryRun, https_redirect: form.get('https_redirect') === 'on' });
      showToast(dryRun ? `Uji coba berhasil untuk ${result.domains.join(', ')}.` : `Sertifikat aktif hingga ${formatDate(result.expires)}.`);
    });
  });
  $('#db-create').addEventListener('click', (event) => detailAction(event.target, () => createDatabase(state.detailSite, null)));
  $('#db-export').addEventListener('click', (event) => detailAction(event.target, () => exportDatabase(state.detailSite, null)));
  $('#sftp-key-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const key = new FormData(event.target).get('public_key').trim();
    detailAction(event.target.querySelector('button'), () => post('/api/sftp/key', { site: state.detailSite, public_key: key }),
      key ? 'Kunci SFTP disimpan.' : 'Akses SFTP dicabut.');
  });
  $('#site-delete').addEventListener('click', (event) => {
    const site = siteByName(state.detailSite);
    if (!site) return;
    const confirmation = window.prompt(`Ketik domain ${site.domain} untuk menghapus website beserta database-nya:`);
    if (confirmation === null) return;
    detailAction(event.target, async () => {
      await post('/api/sites/delete', { site: site.name, confirm_domain: confirmation.trim() });
      closeDetail();
      await loadSites();
    }, 'Website dihapus dan diarsipkan.');
  });

  $('#files-site').addEventListener('change', (event) => {
    state.filesSite = event.target.value;
    state.filesPath = 'public';
    loadFiles();
  });
  $('#files-up').addEventListener('click', () => {
    const parts = state.filesPath.split('/');
    if (parts.length > 1) {
      parts.pop();
      state.filesPath = parts.join('/');
    } else {
      state.filesPath = state.filesPath === 'public' ? 'private' : 'public';
    }
    loadFiles();
  });
  $('#files-mkdir').addEventListener('click', async (event) => {
    const name = window.prompt('Nama folder baru:');
    if (!name) return;
    try {
      await withBusy(event.target, () => post('/api/files', { action: 'mkdir', site: state.filesSite, path: joinPath(state.filesPath, name) }));
      await loadFiles();
    } catch (error) {
      showToast(error.message);
    }
  });
  $('#files-upload').addEventListener('change', async (event) => {
    const files = [...event.target.files];
    const progress = $('#files-progress');
    progress.hidden = false;
    try {
      for (const file of files) {
        progress.value = 0;
        await uploadFile(file, joinPath(state.filesPath, file.name));
      }
      showToast(`${files.length} file diunggah.`);
    } catch (error) {
      showToast(error.message);
    } finally {
      progress.hidden = true;
      event.target.value = '';
      loadFiles();
    }
  });

  $('#restore-refresh').addEventListener('click', loadSnapshots);
  $('#restore-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const form = new FormData(event.target);
    setError($('#restore-error'), '');
    const site = siteByName(form.get('site'));
    if (!site || !form.get('snapshot')) {
      setError($('#restore-error'), 'Pilih website dan snapshot.');
      return;
    }
    if (!window.confirm(`Pulihkan ${site.domain} dari snapshot ${form.get('snapshot')}? Kondisi saat ini akan diarsipkan lalu ditimpa.`)) return;
    try {
      const result = await withBusy(event.target.querySelector('button'), () => post('/api/restore', {
        site: site.name, snapshot: form.get('snapshot'), files: form.get('files') === 'on', database: form.get('database') === 'on',
      }));
      showToast(`Pemulihan selesai. Arsip sebelumnya: ${result.archive}`);
    } catch (error) {
      setError($('#restore-error'), error.message);
    }
  });

  $('#team-create-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const form = new FormData(event.target);
    setError($('#team-error'), '');
    try {
      const credentials = await withBusy(event.target.querySelector('button[type="submit"]'), () => post('/api/users', {
        action: 'create', username: String(form.get('username')).trim(), sites: form.getAll('sites'),
      }));
      event.target.reset();
      showCredentials(credentials);
      await loadTeam();
    } catch (error) {
      setError($('#team-error'), error.message);
    }
  });
  $('#cred-close').addEventListener('click', () => {
    $('#team-credentials').hidden = true;
    $('#cred-password').textContent = '';
    $('#cred-secret').textContent = '';
    $('#cred-qr').removeAttribute('src');
  });

  async function teamAction(button) {
    const username = button.dataset.user;
    const sites = (button.dataset.sites || '').split(' ').filter(Boolean);
    const disabled = button.dataset.disabled === 'true';
    try {
      if (button.dataset.team === 'access') {
        const available = state.sites.map((site) => `${site.domain}`).join(', ');
        const answer = window.prompt(`Domain yang boleh dikelola ${username} (pisahkan dengan spasi).\nTersedia: ${available}`,
          sites.map((name) => siteByName(name)?.domain || name).join(' '));
        if (answer === null) return;
        const names = answer.split(/[\s,]+/).filter(Boolean).map((domain) => state.sites.find((site) => site.domain === domain || site.aliases.includes(domain))?.name || domain);
        await withBusy(button, () => post('/api/users', { action: 'update', username, sites: names, disabled }));
        showToast('Akses diperbarui.');
      } else if (button.dataset.team === 'toggle') {
        await withBusy(button, () => post('/api/users', { action: 'update', username, sites, disabled: !disabled }));
        showToast(disabled ? 'Akun diaktifkan.' : 'Akun dinonaktifkan.');
      } else if (button.dataset.team === 'reset') {
        if (!window.confirm(`Buat kata sandi dan kunci autentikator baru untuk ${username}?`)) return;
        showCredentials(await withBusy(button, () => post('/api/users', { action: 'reset', username })));
      } else if (button.dataset.team === 'delete') {
        if (!window.confirm(`Hapus akun ${username}?`)) return;
        await withBusy(button, () => post('/api/users', { action: 'delete', username }));
        showToast('Akun dihapus.');
      }
      await loadTeam();
    } catch (error) {
      showToast(error.message);
    }
  }

  $('#audit-refresh').addEventListener('click', loadAudit);

  // Admin IP allowlist
  async function loadAdminIPs() {
    try {
      const result = await api('/api/admin-ips');
      state.adminIPs = result.entries;
      $('#admin-ips-current').textContent = result.current_ip;
      const base = result.base.map((cidr) => `<tr><td><code>${escapeHtml(cidr)}</code></td><td>Bawaan instalasi</td><td><span class="status-pill">Tetap</span></td></tr>`);
      const extra = result.entries.map((entry, index) => `<tr><td><code>${escapeHtml(entry.cidr)}</code></td><td>${escapeHtml(entry.note || '—')}</td>
        <td class="row-actions"><button class="button button-danger" type="button" data-admin-ip-remove="${index}">Hapus</button></td></tr>`);
      $('#admin-ips-rows').innerHTML = [...base, ...extra].join('');
    } catch (error) {
      $('#admin-ips-rows').innerHTML = `<tr><td class="empty-row" colspan="3">${escapeHtml(error.message)}</td></tr>`;
    }
  }

  async function saveAdminIPs(entries, button) {
    await withBusy(button, () => api('/api/admin-ips', { method: 'PUT', body: JSON.stringify({ entries }) }));
    await loadAdminIPs();
  }

  $('#admin-ips-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    setError($('#admin-ips-error'), '');
    const entry = { cidr: $('#admin-ip-cidr').value.trim(), note: $('#admin-ip-note').value.trim() };
    try {
      await saveAdminIPs([...(state.adminIPs || []), entry], event.target.querySelector('button[type="submit"]'));
      event.target.reset();
      showToast(`IP ${entry.cidr} diizinkan.`);
    } catch (error) {
      setError($('#admin-ips-error'), error.message);
    }
  });

  document.addEventListener('click', async (event) => {
    const button = event.target.closest('button[data-admin-ip-remove]');
    if (!button) return;
    const index = Number(button.dataset.adminIpRemove);
    const entry = state.adminIPs[index];
    if (!entry || !window.confirm(`Hapus ${entry.cidr} dari daftar IP panel?`)) return;
    try {
      await saveAdminIPs(state.adminIPs.filter((_, i) => i !== index), button);
      showToast(`IP ${entry.cidr} dihapus.`);
    } catch (error) {
      showToast(error.message);
    }
  });
})();
