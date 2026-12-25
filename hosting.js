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
  const can = (feature) => isOwner() || !(state.session?.denied || []).includes(feature);
  const FEATURE_LABELS = { files: 'File', database: 'Database', ssl: 'SSL', backup: 'Backup', settings: 'Pengaturan', logs: 'Log' };

  function formatDate(value) {
    if (!value || value.startsWith('0001-')) return '—';
    return new Intl.DateTimeFormat(LOCALE, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(value));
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
    loadSiteUsage();
    renderDatabaseRows();
    renderSSLRows();
    renderSftpAccounts();
    if (state.filesSite && !siteByName(state.filesSite)) resetFileManager('');
    renderFilesPicker();
    siteOptions($('#restore-site'), $('#restore-site').value);
    if (state.detailSite) renderDetail();
    document.dispatchEvent(new CustomEvent('nusa:sites', { detail: state.sites }));
  }

  function sslBadge(site) {
    const days = sslDaysLeft(site);
    if (days === null) return '<span class="badge badge-muted">Belum ada SSL</span>';
    if (days < 0) return '<span class="badge badge-danger">SSL kedaluwarsa</span>';
    if (days < 14) return `<span class="badge badge-warn">SSL habis ${days} hari lagi</span>`;
    return `<span class="badge badge-ok">${icon('lock')} Aman</span>`;
  }

  function renderManagedSites() {
    const query = ($('#managed-search')?.value || '').trim().toLowerCase();
    const sites = state.sites.filter((site) => !query || [site.domain, ...site.aliases].join(' ').toLowerCase().includes(query));
    const empty = !state.sites.length
      ? (isOwner() ? 'Belum ada website. Klik <strong>+ Buat website</strong> untuk memulai.' : 'Belum ada website yang ditugaskan kepada Anda.')
      : 'Tidak ada website yang cocok dengan pencarian.';
    $('#managed-sites').innerHTML = sites.length ? sites.map((site) => {
      const name = escapeHtml(site.name);
      const domain = escapeHtml(site.domain);
      const extra = [...site.aliases, ...(site.subdomains || []).map((sub) => sub.host)];
      return `<article class="site-card${site.suspended ? ' is-suspended' : ''}">
        <div class="site-card-main">
          <span class="site-avatar" aria-hidden="true">${escapeHtml(site.domain.charAt(0).toUpperCase())}</span>
          <div class="site-card-title">
            <div class="site-card-name"><button class="site-domain-link" type="button" data-manage="${name}" title="Kelola ${domain}">${domain}</button>${sslBadge(site)}${site.suspended ? `<span class="badge badge-danger">${icon('pause-circle')} Ditangguhkan</span>` : '<span class="badge badge-ok">● Aktif</span>'}</div>
            <div class="site-card-meta"><span>${site.php ? `PHP ${escapeHtml(site.php_version || '')}` : 'HTML statis'}</span><span>Paket ${escapeHtml(site.package || 'default')}</span><span>Akun <code>${name}</code></span>${site.database ? '<span>Database ✓</span>' : ''}${extra.length ? `<span title="${escapeHtml(extra.join(', '))}">+${extra.length} alias/subdomain</span>` : ''}</div>
            <div class="site-card-usage" data-usage="${name}">${usageMarkup(state.usage?.[site.name])}</div>
          </div>
          <a class="button button-secondary site-visit" href="${site.has_certificate ? 'https' : 'http'}://${domain}/" target="_blank" rel="noopener noreferrer">Kunjungi ${icon('external')}</a>
        </div>
        <div class="site-card-actions">
          <button class="button button-primary" type="button" data-manage="${name}">${icon('settings')} Kelola</button>
          ${can('files') ? `<button class="button button-secondary" type="button" data-browse="${name}">${icon('folder')} Manajer file</button>` : ''}
          ${can('ssl') ? `<button class="button button-secondary" type="button" data-manage="${name}" data-open-tab="ssl">${icon('lock')} SSL</button>` : ''}
          ${isOwner() ? `<button class="button ${site.suspended ? 'button-success' : 'button-secondary'}" type="button" data-suspend="${name}">${site.suspended ? `${icon('play-circle')} Aktifkan` : `${icon('pause-circle')} Tangguhkan`}</button>
          <button class="button button-danger" type="button" data-manage="${name}" data-open-tab="delete">${icon('trash')} Hapus</button>` : ''}
        </div>
      </article>`;
    }).join('') : `<p class="empty-row site-cards-empty">${empty}</p>`;
  }

  function usageMarkup(status) {
    if (!status) return '<span class="usage-label">Disk: memuat…</span>';
    if (!status.limit_bytes) return `<span class="usage-label">Disk: ${humanBytes(status.used_bytes)}</span>`;
    const percent = Math.min(100, Math.round((status.used_bytes / status.limit_bytes) * 100));
    const level = percent >= 95 ? 'is-danger' : percent >= 85 ? 'is-warn' : '';
    return `<span class="usage-label">Disk ${humanBytes(status.used_bytes)} / ${humanBytes(status.limit_bytes)} (${percent}%)</span><progress class="usage-bar ${level}" max="100" value="${percent}">${percent}%</progress>`;
  }

  async function loadSiteUsage() {
    const names = state.sites.map((site) => site.name);
    state.usage = state.usage || {};
    await Promise.all(names.map(async (name) => {
      try {
        state.usage[name] = await api(`/api/sites/status?site=${encodeURIComponent(name)}`);
      } catch {
        state.usage[name] = { used_bytes: NaN, limit_bytes: 0 };
      }
      const slot = document.querySelector(`[data-usage="${CSS.escape(name)}"]`);
      if (slot) slot.innerHTML = usageMarkup(state.usage[name]);
    }));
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
      <td>${sslPill(site)}${site.has_certificate && site.https_redirect ? '<small class="cell-sub">HTTPS otomatis aktif</small>' : ''}</td>
      <td>${formatDate(site.cert_expires)}</td>
      <td class="row-actions"><button class="button ${site.has_certificate ? 'button-secondary' : 'button-primary'}" type="button" data-manage="${escapeHtml(site.name)}" data-open-tab="ssl">${site.has_certificate ? 'Perbarui SSL' : 'Pasang SSL'}</button></td>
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
    $('#db-danger').hidden = !(isOwner() && site.database);
    $('#sftp-detail').innerHTML = `Host: IP WireGuard VPS · port 22 · pengguna <code>${escapeHtml(site.sftp_user)}</code> · hanya kunci SSH.${site.sftp_key_fingerprint ? `<br>Kunci aktif: <code>${escapeHtml(site.sftp_key_fingerprint)}</code>` : '<br>Belum ada kunci.'}`;
    const values = $('#site-detail-values');
    values.innerHTML = '<div class="stat"><span>Disk</span><strong>Memuat…</strong></div>';
    try {
      const status = await api(`/api/sites/status?site=${encodeURIComponent(site.name)}`);
      if (state.detailSite !== site.name) return;
      const phpState = status.php_state === 'active' ? 'Berjalan' : (status.php_state || '—');
      values.innerHTML = `<div class="stat"><span>Disk</span><strong>${humanBytes(status.used_bytes)} / ${humanBytes(status.limit_bytes)}</strong></div>
        <div class="stat"><span>File</span><strong>${status.used_inodes.toLocaleString(LOCALE)} / ${status.limit_inodes.toLocaleString(LOCALE)}</strong></div>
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
  const fm = { entries: [], selected: new Set(), history: [], tree: new Map(), expanded: new Set(['public']), editing: '', dirty: false };

  function joinPath(base, name) {
    return base ? `${base.replace(/\/+$/, '')}/${name}` : name;
  }

  function parentPath(path) {
    return path.includes('/') ? path.slice(0, path.lastIndexOf('/')) : '';
  }

  // normalizeFilePath turns user input into a site path; relative input is resolved from the current folder.
  function normalizeFilePath(input) {
    const text = String(input || '').trim();
    const absolute = text.startsWith('/') || /^(public|private)(\/|$)/.test(text);
    const parts = (absolute ? '' : `${state.filesPath}/`).concat(text).split('/');
    const result = [];
    for (const part of parts) {
      if (!part || part === '.') continue;
      if (part === '..') result.pop(); else result.push(part);
    }
    return result.join('/');
  }

  function permissionString(mode, type) {
    const value = Number.parseInt(mode, 8);
    if (Number.isNaN(value)) return mode || '—';
    const letters = 'rwxrwxrwx';
    let text = type === 'dir' ? 'd' : type === 'symlink' ? 'l' : '-';
    for (let bit = 0; bit < 9; bit += 1) text += value & (1 << (8 - bit)) ? letters[bit] : '-';
    return text;
  }

  function fileIcon(entry) {
    if (entry.type === 'dir') return '<span class="fm-icon fm-icon-dir" aria-hidden="true"></span>';
    const ext = entry.name.includes('.') ? entry.name.split('.').pop().toLowerCase() : '';
    const kind = ({ zip: 'zip', gz: 'zip', tar: 'zip', sql: 'db', php: 'code', js: 'code', css: 'code', html: 'code', htm: 'code', json: 'code',
      png: 'img', jpg: 'img', jpeg: 'img', gif: 'img', webp: 'img', svg: 'img', ico: 'img' })[ext] || 'file';
    return `<span class="fm-icon fm-icon-${kind}" aria-hidden="true">${escapeHtml(ext.slice(0, 4))}</span>`;
  }

  async function listFolder(path) {
    const result = await api(`/api/files?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(path)}`);
    return result.entries.sort((a, b) => (a.type === 'dir') === (b.type === 'dir') ? a.name.localeCompare(b.name) : a.type === 'dir' ? -1 : 1);
  }

  function rememberFolders(path, entries) {
    fm.tree.set(path, entries.filter((entry) => entry.type === 'dir').map((entry) => entry.name));
  }

  function renderTree() {
    const node = (path, name, depth) => {
      const open = fm.expanded.has(path);
      const children = fm.tree.get(path);
      const leaf = Array.isArray(children) && children.length === 0;
      let html = `<div class="fm-node${path === state.filesPath ? ' active' : ''}" role="treeitem" aria-expanded="${open}" data-depth="${Math.min(depth, 10)}">
        <button class="fm-caret" type="button" data-tree-toggle="${escapeHtml(path)}" aria-label="${open ? 'Tutup' : 'Buka'} ${escapeHtml(name)}"${leaf ? ' hidden' : ''}>${open ? '▾' : '▸'}</button>
        <button class="fm-node-name" type="button" data-tree-open="${escapeHtml(path)}"><span class="fm-icon fm-icon-dir" aria-hidden="true"></span>${escapeHtml(name)}</button></div>`;
      if (open && children) html += children.map((child) => node(joinPath(path, child), child, depth + 1)).join('');
      return html;
    };
    $('#files-tree').innerHTML = state.filesSite ? node('public', 'public', 0) + node('private', 'private', 0) : '';
  }

  async function toggleTree(path) {
    if (fm.expanded.has(path)) {
      fm.expanded.delete(path);
    } else {
      fm.expanded.add(path);
      if (!fm.tree.has(path)) {
        try { rememberFolders(path, await listFolder(path)); } catch (error) { showToast(error.message); fm.expanded.delete(path); }
      }
    }
    renderTree();
  }

  function selectedEntries() {
    return fm.entries.filter((entry) => fm.selected.has(entry.name));
  }

  function updateSelection() {
    const selected = selectedEntries();
    const single = selected.length === 1 ? selected[0] : null;
    const isFile = single?.type === 'file';
    const rules = {
      one: Boolean(single), many: selected.length > 0, file: isFile,
      zip: isFile && /\.zip$/i.test(single.name), sql: isFile && /\.sql$/i.test(single.name),
    };
    document.querySelectorAll('#files-manager .fm-tool').forEach((tool) => {
      const disabled = !state.filesSite || (tool.dataset.needs && !rules[tool.dataset.needs]);
      if (tool.tagName === 'BUTTON') tool.disabled = Boolean(disabled);
      else tool.classList.toggle('disabled', Boolean(disabled));
    });
    document.querySelectorAll('#files-rows tr[data-name]').forEach((row) => {
      const checked = fm.selected.has(row.dataset.name);
      row.classList.toggle('selected', checked);
      row.querySelector('input').checked = checked;
    });
    const all = $('#files-check-all');
    all.checked = fm.entries.length > 0 && selected.length === fm.entries.length;
    all.indeterminate = selected.length > 0 && selected.length < fm.entries.length;
    $('#files-selection').textContent = selected.length ? `${selected.length} dipilih` : `${fm.entries.length} item`;
  }

  async function loadFiles() {
    const rows = $('#files-rows');
    const site = siteByName(state.filesSite);
    $('#files-domain').textContent = site ? site.domain : '—';
    $('#files-path').value = `/${state.filesPath}`;
    fm.selected.clear();
    fm.entries = [];
    $('#files-picker').hidden = Boolean(site);
    $('#files-manager').hidden = !site;
    if (!site) {
      renderFilesPicker();
      return;
    }
    for (let path = state.filesPath; path; path = parentPath(path)) fm.expanded.add(path);
    renderTree();
    rows.innerHTML = '<tr><td class="empty-row" colspan="5">Memuat…</td></tr>';
    try {
      fm.entries = await listFolder(state.filesPath);
      rememberFolders(state.filesPath, fm.entries);
      rows.innerHTML = fm.entries.length ? fm.entries.map((entry) => {
        const name = escapeHtml(entry.name);
        const label = entry.type === 'dir'
          ? `<button class="fm-name fm-name-dir" type="button" data-open-dir="${name}">${name}</button>`
          : `<span class="fm-name">${name}${entry.type === 'symlink' ? ' <small>(tautan)</small>' : ''}</span>`;
        return `<tr data-name="${name}" data-type="${escapeHtml(entry.type)}">
          <td class="fm-check"><input type="checkbox" aria-label="Pilih ${name}"></td>
          <td><span class="fm-name-cell">${fileIcon(entry)}${label}</span></td>
          <td>${entry.type === 'file' ? humanBytes(entry.size) : '—'}</td>
          <td>${formatDate(entry.modified)}</td>
          <td><code class="fm-perm" title="${escapeHtml(entry.mode || '')}">${permissionString(entry.mode, entry.type)}</code></td>
        </tr>`;
      }).join('') : '<tr><td class="empty-row" colspan="5">Folder kosong. Seret file ke sini untuk mengunggah.</td></tr>';
    } catch (error) {
      rows.innerHTML = `<tr><td class="empty-row" colspan="5">${escapeHtml(error.message)}</td></tr>`;
    }
    renderTree();
    updateSelection();
  }

  function openFolder(path, remember = true) {
    if (remember && path !== state.filesPath) fm.history.push(state.filesPath);
    state.filesPath = path;
    loadFiles();
  }

  function renderFilesPicker() {
    $('#files-picker-list').innerHTML = state.sites.length ? state.sites.map((site) => `<button class="site-pick" type="button" data-fm-pick="${escapeHtml(site.name)}">
      <span class="site-avatar" aria-hidden="true">${escapeHtml(site.domain.charAt(0).toUpperCase())}</span>
      <span><strong>${escapeHtml(site.domain)}</strong><small>${site.php ? `PHP ${escapeHtml(site.php_version || '')}` : 'HTML statis'} · akun ${escapeHtml(site.name)}${site.suspended ? ' · ditangguhkan' : ''}</small></span>
    </button>`).join('') : '<p class="empty-row">Belum ada website yang dapat Anda kelola.</p>';
  }

  function resetFileManager(site) {
    state.filesSite = site;
    state.filesPath = 'public';
    fm.history = [];
    fm.tree.clear();
    fm.expanded = new Set(['public']);
  }

  async function fileRequest(button, body) {
    return withBusy(button, () => post('/api/files', { site: state.filesSite, ...body }));
  }

  function copyName(name) {
    const dot = name.lastIndexOf('.');
    return dot > 0 ? `${name.slice(0, dot)}-salinan${name.slice(dot)}` : `${name}-salinan`;
  }

  async function runFileTool(action, button) {
    const selected = selectedEntries();
    const current = state.filesPath;
    try {
      if (action === 'newfile' || action === 'mkdir') {
        const name = window.prompt(action === 'mkdir' ? 'Nama folder baru:' : 'Nama file baru:');
        if (!name?.trim()) return;
        await fileRequest(button, { action: action === 'mkdir' ? 'mkdir' : 'touch', path: normalizeFilePath(name) });
        fm.tree.delete(current);
        showToast(action === 'mkdir' ? 'Folder dibuat.' : 'File dibuat.');
      } else if (action === 'delete') {
        const names = selected.map((entry) => entry.name);
        if (!window.confirm(`Hapus ${names.length} item berikut? Tindakan ini tidak dapat dibatalkan.\n\n${names.slice(0, 10).join('\n')}${names.length > 10 ? '\n…' : ''}`)) return;
        for (const name of names) await fileRequest(button, { action: 'delete', path: joinPath(current, name) });
        fm.tree.delete(current);
        showToast(`${names.length} item dihapus.`);
      } else if (action === 'copy' || action === 'move') {
        const answer = window.prompt(`${action === 'copy' ? 'Salin' : 'Pindahkan'} ${selected.length} item ke folder:`, `/${current}`);
        if (answer === null) return;
        const destination = normalizeFilePath(answer);
        if (action === 'move' && destination === current) return;
        for (const entry of selected) {
          const target = joinPath(destination, destination === current ? copyName(entry.name) : entry.name);
          await fileRequest(button, { action: action === 'copy' ? 'copy' : 'rename', path: joinPath(current, entry.name), new_path: target });
        }
        fm.tree.clear();
        showToast(`${selected.length} item ${action === 'copy' ? 'disalin' : 'dipindahkan'} ke /${destination}.`);
      } else if (action === 'rename') {
        const name = window.prompt('Nama baru:', selected[0].name);
        if (!name?.trim() || name === selected[0].name) return;
        if (name.includes('/')) throw new Error('Gunakan Pindah untuk memindahkan ke folder lain.');
        await fileRequest(button, { action: 'rename', path: joinPath(current, selected[0].name), new_path: joinPath(current, name.trim()) });
        fm.tree.delete(current);
        showToast('Nama diganti.');
      } else if (action === 'edit') {
        await openEditor(joinPath(current, selected[0].name));
        return;
      } else if (action === 'compress') {
        const suggested = selected.length === 1 ? `${selected[0].name.replace(/\.[^.]+$/, '') || selected[0].name}.zip` : 'arsip.zip';
        let name = window.prompt('Nama arsip .zip (dibuat di folder ini):', suggested);
        if (!name?.trim()) return;
        name = name.trim();
        if (!/\.zip$/i.test(name)) name += '.zip';
        const result = await fileRequest(button, { action: 'compress', path: normalizeFilePath(name), paths: selected.map((entry) => joinPath(current, entry.name)) });
        showToast(`${result?.files ?? 0} file dikompres ke ${name}.`);
      } else if (action === 'extract') {
        const result = await fileRequest(button, { action: 'extract', path: joinPath(current, selected[0].name) });
        fm.tree.delete(current);
        showToast(`${result?.files ?? 0} file diekstrak.`);
      } else if (action === 'download') {
        const link = document.createElement('a');
        link.href = `/api/files/download?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(joinPath(current, selected[0].name))}`;
        link.download = selected[0].name;
        link.click();
        return;
      } else if (action === 'import') {
        const path = joinPath(current, selected[0].name);
        if (!window.confirm(`Impor ${path} ke database website? Data dengan nama tabel yang sama akan ditimpa.`)) return;
        await withBusy(button, () => post('/api/databases', { action: 'import', site: state.filesSite, path }));
        showToast('Database berhasil diimpor.');
      } else if (action === 'repair') {
        if (!window.confirm('Perbaiki izin folder public agar dapat dibaca web server?')) return;
        const result = await fileRequest(button, { action: 'repair', path: 'public' });
        showToast(`Izin diperbaiki (${result?.fixed ?? 0} item).`);
      }
      await loadFiles();
    } catch (error) {
      showToast(error.message);
      loadFiles();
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

  async function uploadFiles(files) {
    if (!files.length || !state.filesSite) return;
    const existing = files.filter((file) => fm.entries.some((entry) => entry.name === file.name));
    if (existing.length && !window.confirm(`${existing.length} file sudah ada dan akan ditimpa:\n${existing.slice(0, 10).map((file) => file.name).join('\n')}\n\nLanjutkan?`)) return;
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
      loadFiles();
    }
  }

  async function openEditor(path) {
    const result = await api(`/api/files/read?site=${encodeURIComponent(state.filesSite)}&path=${encodeURIComponent(path)}`);
    fm.editing = path;
    fm.dirty = false;
    $('#files-editor-title').textContent = `Edit ${path.split('/').pop()}`;
    $('#files-editor-path').textContent = `${siteByName(state.filesSite)?.domain || ''}: /${path}`;
    $('#files-editor-text').value = result.content;
    $('#files-editor-status').textContent = humanBytes(result.size);
    setError($('#files-editor-error'), '');
    $('#files-editor').showModal();
    $('#files-editor-text').focus();
  }

  async function saveEditor() {
    const button = $('#files-editor-save');
    setError($('#files-editor-error'), '');
    try {
      const blob = new Blob([$('#files-editor-text').value], { type: 'application/octet-stream' });
      await withBusy(button, () => uploadFile(blob, fm.editing));
      fm.dirty = false;
      $('#files-editor-status').textContent = `Tersimpan ${new Intl.DateTimeFormat(LOCALE, { timeStyle: 'short' }).format(new Date())}`;
      showToast('File disimpan.');
      loadFiles();
    } catch (error) {
      setError($('#files-editor-error'), error.message);
    }
  }

  function closeEditor() {
    if (fm.dirty && !window.confirm('Perubahan belum disimpan. Tutup editor?')) return;
    $('#files-editor').close();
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
  function renderTeamSites(selected = [], target = '#team-sites') {
    $(target).innerHTML = '<legend class="field-label">Website yang boleh dikelola</legend>' + (state.sites.length ? state.sites.map((site) =>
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
        <td>${(user.denied || []).length ? `<span class="status-pill state-offline">Tanpa ${escapeHtml(user.denied.map((feature) => (window.t || String)(FEATURE_LABELS[feature] || feature)).join(', '))}</span>` : '<span class="status-pill">Semua fitur</span>'}</td>
        <td>${user.disabled ? '<span class="status-pill state-offline">Nonaktif</span>' : '<span class="status-pill">Aktif</span>'}</td>
        <td class="row-actions">
          <button class="button button-secondary" type="button" data-team="access" data-user="${escapeHtml(user.username)}" data-sites="${escapeHtml(user.sites.join(' '))}" data-denied="${escapeHtml((user.denied || []).join(' '))}" data-disabled="${user.disabled}">Ubah akses</button>
          <button class="button button-secondary" type="button" data-team="toggle" data-user="${escapeHtml(user.username)}" data-sites="${escapeHtml(user.sites.join(' '))}" data-denied="${escapeHtml((user.denied || []).join(' '))}" data-disabled="${user.disabled}">${user.disabled ? 'Aktifkan' : 'Nonaktifkan'}</button>
          <button class="button button-secondary" type="button" data-team="reset" data-user="${escapeHtml(user.username)}">Reset kredensial</button>
          <button class="button button-danger" type="button" data-team="delete" data-user="${escapeHtml(user.username)}">Hapus</button>
        </td></tr>`).join('') : '<tr><td class="empty-row" colspan="5">Belum ada anggota tim.</td></tr>';
    } catch (error) {
      $('#team-rows').innerHTML = `<tr><td class="empty-row" colspan="5">${escapeHtml(error.message)}</td></tr>`;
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
    document.querySelectorAll('[data-feature]').forEach((element) => { element.hidden = !can(element.dataset.feature); });
    $('#profile-name').textContent = session.username;
    $('#profile-avatar').textContent = session.username.slice(0, 2).toUpperCase();
    $('#dashboard-greeting').textContent = `Selamat datang, ${owner ? 'Administrator' : session.username}`;
    $('#profile-role').textContent = owner ? 'Owner' : 'Anggota tim';
    $('#settings-role').textContent = owner ? 'Owner' : 'Anggota tim';
    if (session.hosting) loadSites();
  }

  function onNavigate(page) {
    if (!state.session) return;
    if (!isOwner() && ['domains', 'services', 'restore', 'team', 'audit', 'admin-ips', 'packages', 'processes', 'php', 'hub-backups', 'hub-server', 'site-backups', 'site-create', 'site-state', 'server-logs', 'mariadb', 'ssh', 'version'].includes(page)) {
      navigate('websites');
      return;
    }
    if (page === 'files' && !can('files')) {
      navigate('websites');
      return;
    }
    if (page === 'files') {
      const chosen = state.openingFiles;
      state.openingFiles = false;
      loadSites().then(() => {
        if (!chosen) resetFileManager(state.sites.length === 1 ? state.sites[0].name : '');
        loadFiles();
      });
    }
    if (page === 'site-create') {
      setError($('#site-create-error'), '');
      window.setTimeout(() => $('#site-domain')?.focus(), 50);
    }
    if (page === 'websites' && !state.openingDetail) closeDetail();
    if (['dashboard', 'websites', 'databases', 'ssl', 'sftp-accounts', 'site-backups'].includes(page)) loadSites();
    if (page === 'restore') loadSites().then(loadSnapshots);
    if (page === 'team') loadSites().then(loadTeam);
    if (page === 'audit') loadAudit();
    if (page === 'admin-ips') loadAdminIPs();
    document.dispatchEvent(new CustomEvent('nusa:page', { detail: page }));
  }

  window.nusaHosting = {
    onSession, onNavigate, state, openCreate: () => navigate('site-create'),
    loadSites, siteByName, post, withBusy, formatDate, setError, openDetail, isOwner, sslText, can, FEATURE_LABELS,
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
    if (target.dataset.fmPick) {
      resetFileManager(target.dataset.fmPick);
      loadFiles();
    }
    if (target.dataset.browse) {
      resetFileManager(target.dataset.browse);
      state.openingFiles = true;
      navigate('files');
    }
    if (target.dataset.dbCreate) {
      try { await createDatabase(target.dataset.dbCreate, target); } catch (error) { showToast(error.message); }
    }
    if (target.dataset.dbExport) {
      try { await exportDatabase(target.dataset.dbExport, target); } catch (error) { showToast(error.message); }
    }
    if (target.dataset.team) teamAction(target);
  });

  $('#site-detail-close').addEventListener('click', closeDetail);
  $('#site-detail-files').addEventListener('click', () => {
    resetFileManager(state.detailSite);
    state.openingFiles = true;
    navigate('files');
  });
  document.querySelectorAll('#site-detail .tab').forEach((tab) => tab.addEventListener('click', () => showTab(tab.dataset.tab)));
  $('#managed-search').addEventListener('input', renderManagedSites);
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

  $('#files-change-site').addEventListener('click', () => {
    resetFileManager('');
    loadFiles();
  });
  $('#files-manager').addEventListener('click', (event) => {
    const button = event.target.closest('button');
    if (button?.dataset.fm) {
      const action = button.dataset.fm;
      if (action === 'home') openFolder('public');
      else if (action === 'back') { if (fm.history.length) openFolder(fm.history.pop(), false); }
      else if (action === 'refresh') { fm.tree.clear(); loadFiles(); }
      else if (action === 'select-all') { fm.entries.forEach((entry) => fm.selected.add(entry.name)); updateSelection(); }
      else if (action === 'select-none') { fm.selected.clear(); updateSelection(); }
      else runFileTool(action, button);
      return;
    }
    if (button?.dataset.treeToggle) return toggleTree(button.dataset.treeToggle);
    if (button?.dataset.treeOpen) return openFolder(button.dataset.treeOpen);
    if (button?.dataset.openDir) return openFolder(joinPath(state.filesPath, button.dataset.openDir));
    const row = event.target.closest('#files-rows tr[data-name]');
    if (!row) return;
    const name = row.dataset.name;
    if (event.target.matches('input[type="checkbox"]') || event.ctrlKey || event.metaKey) {
      if (fm.selected.has(name)) fm.selected.delete(name); else fm.selected.add(name);
    } else {
      const only = fm.selected.size === 1 && fm.selected.has(name);
      fm.selected.clear();
      if (!only) fm.selected.add(name);
    }
    updateSelection();
  });
  $('#files-rows').addEventListener('dblclick', (event) => {
    const row = event.target.closest('tr[data-name]');
    if (!row || event.target.closest('button, input')) return;
    if (row.dataset.type === 'dir') openFolder(joinPath(state.filesPath, row.dataset.name));
    else if (row.dataset.type === 'file') openEditor(joinPath(state.filesPath, row.dataset.name)).catch((error) => showToast(error.message));
  });
  $('#files-check-all').addEventListener('change', (event) => {
    fm.selected = new Set(event.target.checked ? fm.entries.map((entry) => entry.name) : []);
    updateSelection();
  });
  $('#files-path-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const path = normalizeFilePath($('#files-path').value.startsWith('/') ? $('#files-path').value : `/${$('#files-path').value}`);
    openFolder(path || 'public');
  });
  $('#files-upload').addEventListener('change', async (event) => {
    await uploadFiles([...event.target.files]);
    event.target.value = '';
  });
  const drop = $('#files-drop');
  drop.addEventListener('dragover', (event) => {
    if (!event.dataTransfer?.types.includes('Files')) return;
    event.preventDefault();
    drop.classList.add('dragging');
  });
  drop.addEventListener('dragleave', (event) => { if (!drop.contains(event.relatedTarget)) drop.classList.remove('dragging'); });
  drop.addEventListener('drop', (event) => {
    event.preventDefault();
    drop.classList.remove('dragging');
    uploadFiles([...(event.dataTransfer?.files || [])]);
  });
  $('#files-editor-form').addEventListener('submit', (event) => { event.preventDefault(); saveEditor(); });
  $('#files-editor-text').addEventListener('input', () => { fm.dirty = true; });
  $('#files-editor-text').addEventListener('keydown', (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 's') { event.preventDefault(); saveEditor(); }
    if (event.key === 'Tab') {
      event.preventDefault();
      event.target.setRangeText('\t', event.target.selectionStart, event.target.selectionEnd, 'end');
      fm.dirty = true;
    }
  });
  $('#files-editor-close').addEventListener('click', closeEditor);
  $('#files-editor-cancel').addEventListener('click', closeEditor);
  $('#files-editor').addEventListener('keydown', (event) => {
    if (event.key !== 'Escape') return;
    event.preventDefault();
    closeEditor();
  });
  $('#files-editor').addEventListener('cancel', (event) => {
    if (fm.dirty && !window.confirm('Perubahan belum disimpan. Tutup editor?')) event.preventDefault();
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
        action: 'create', username: String(form.get('username')).trim(), sites: form.getAll('sites'), denied: deniedFrom(form.getAll('features')),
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

  const deniedFrom = (allowed) => Object.keys(FEATURE_LABELS).filter((feature) => !allowed.includes(feature));

  function openTeamEdit(username, sites, denied, disabled) {
    state.teamEditing = username;
    $('#team-edit-user').textContent = username;
    renderTeamSites(sites, '#team-edit-sites');
    document.querySelectorAll('#team-edit-features input[name="features"]').forEach((input) => { input.checked = !denied.includes(input.value); });
    $('#team-edit-disabled').checked = disabled;
    setError($('#team-edit-error'), '');
    $('#team-edit').showModal();
  }
  $('#team-edit-close').addEventListener('click', () => $('#team-edit').close());
  $('#team-edit-cancel').addEventListener('click', () => $('#team-edit').close());
  $('#team-edit-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    const form = new FormData(event.target);
    setError($('#team-edit-error'), '');
    try {
      await withBusy(event.target.querySelector('button[type="submit"]'), () => post('/api/users', {
        action: 'update', username: state.teamEditing, sites: form.getAll('sites'), denied: deniedFrom(form.getAll('features')), disabled: $('#team-edit-disabled').checked,
      }));
      $('#team-edit').close();
      showToast('Akses diperbarui.');
      await loadTeam();
    } catch (error) {
      setError($('#team-edit-error'), error.message);
    }
  });

  async function teamAction(button) {
    const username = button.dataset.user;
    const sites = (button.dataset.sites || '').split(' ').filter(Boolean);
    const denied = (button.dataset.denied || '').split(' ').filter(Boolean);
    const disabled = button.dataset.disabled === 'true';
    try {
      if (button.dataset.team === 'access') {
        openTeamEdit(username, sites, denied, disabled);
        return;
      } else if (button.dataset.team === 'toggle') {
        await withBusy(button, () => post('/api/users', { action: 'update', username, sites, denied, disabled: !disabled }));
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
