(() => {
  const hosting = window.nusaHosting;
  if (!hosting) return;
  const $ = (selector) => document.querySelector(selector);
  const { post, withBusy, formatDate, setError, siteByName, loadSites, isOwner } = hosting;
  const local = { subdomains: [], redirects: [], cron: [], packages: [], phpVersions: [], processTimer: undefined };

  const current = () => siteByName(hosting.state.detailSite);
  const configure = (action, payload, extra = {}) => post('/api/site/config', { site: hosting.state.detailSite, action, payload, ...extra });

  async function run(button, action, success) {
    setError($('#site-detail-error'), '');
    try {
      const result = await withBusy(button, action);
      if (success) showToast(typeof success === 'function' ? success(result) : success);
      return result;
    } catch (error) {
      setError($('#site-detail-error'), error.message);
      showToast(error.message);
      return undefined;
    }
  }

  // ---- Theme -------------------------------------------------------------
  function applyTheme(theme) {
    document.documentElement.classList.toggle('dark', theme === 'dark');
  }
  applyTheme(localStorage.getItem('nusa-theme') || (window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light'));
  $('#theme-toggle')?.addEventListener('click', () => {
    const next = document.documentElement.classList.contains('dark') ? 'light' : 'dark';
    localStorage.setItem('nusa-theme', next);
    applyTheme(next);
  });

  // ---- Color scheme ------------------------------------------------------
  const SCHEMES = ['indigo', 'evergreen', 'ocean', 'cloud', 'violet', 'slate'];
  function applyScheme(scheme) {
    const value = SCHEMES.includes(scheme) ? scheme : 'indigo';
    if (value === 'indigo') document.documentElement.removeAttribute('data-scheme');
    else document.documentElement.dataset.scheme = value;
    document.querySelectorAll('[data-scheme-set]').forEach((button) => {
      button.setAttribute('aria-pressed', String(button.dataset.schemeSet === value));
    });
    const accent = getComputedStyle(document.documentElement).getPropertyValue('--accent').trim();
    if (accent) document.querySelector('meta[name="theme-color"]')?.setAttribute('content', accent);
  }
  applyScheme(localStorage.getItem('nusa-scheme'));
  const schemeToggle = $('#scheme-toggle');
  const schemePanel = $('#scheme-panel');
  function setSchemePanel(open) {
    if (!schemePanel) return;
    schemePanel.hidden = !open;
    schemeToggle?.setAttribute('aria-expanded', String(open));
  }
  schemeToggle?.addEventListener('click', (event) => {
    event.stopPropagation();
    setSchemePanel(schemePanel.hidden);
  });
  schemePanel?.addEventListener('click', (event) => {
    const button = event.target.closest('[data-scheme-set]');
    if (!button) return;
    localStorage.setItem('nusa-scheme', button.dataset.schemeSet);
    applyScheme(button.dataset.schemeSet);
  });
  document.addEventListener('click', (event) => {
    if (schemePanel && !schemePanel.hidden && !event.target.closest('.scheme-menu')) setSchemePanel(false);
  });
  document.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && schemePanel && !schemePanel.hidden) { setSchemePanel(false); schemeToggle?.focus(); }
  });

  // ---- Sidebar rail toggle -------------------------------------------------
  function applySidebar(collapsed) {
    document.documentElement.classList.toggle('sidebar-collapsed', collapsed);
    const toggle = $('#sidebar-toggle');
    toggle?.setAttribute('aria-expanded', String(!collapsed));
    toggle?.setAttribute('aria-label', collapsed ? 'Tampilkan sidebar' : 'Ciutkan sidebar');
  }
  document.querySelectorAll('.side-nav .nav-link').forEach((link) => {
    if (!link.title) link.title = [...link.childNodes].filter((node) => node.nodeType === Node.TEXT_NODE).map((node) => node.textContent).join('').trim();
  });
  applySidebar(localStorage.getItem('nusa-sidebar') === 'collapsed');
  $('#sidebar-toggle')?.addEventListener('click', () => {
    const collapsed = !document.documentElement.classList.contains('sidebar-collapsed');
    localStorage.setItem('nusa-sidebar', collapsed ? 'collapsed' : 'expanded');
    applySidebar(collapsed);
  });

  // ---- Global search (Ctrl+K) ---------------------------------------------
  const searchInput = $('#global-search');
  const searchResults = $('#global-search-results');
  function searchItems(query) {
    const q = query.trim().toLowerCase();
    if (!q) return [];
    const menu = [...document.querySelectorAll('.side-nav .nav-link[data-page], .hub-tile[data-page]')]
      .filter((link) => !link.closest('[hidden]') && !link.hidden)
      .map((link) => ({
        label: (link.querySelector('strong') || link).textContent.trim(),
        group: link.closest('.page-view')?.dataset.title || 'Menu',
        page: link.dataset.page,
        intent: link.dataset.intent || '',
      }));
    const sites = hosting.state.sites.map((site) => ({ label: site.domain, group: 'Website', site: site.name, extra: [...site.aliases, ...(site.subdomains || []).map((sub) => sub.host)].join(' ') }));
    return [...menu, ...sites].filter((item) => `${item.label} ${item.group} ${item.extra || ''}`.toLowerCase().includes(q)).slice(0, 10);
  }
  function renderSearch() {
    const items = searchItems(searchInput.value);
    local.searchItems = items;
    searchResults.hidden = !searchInput.value.trim();
    searchResults.innerHTML = items.length ? items.map((item, index) =>
      `<button type="button" class="search-item" data-search-index="${index}"><span>${escapeHtml(item.label)}</span><small>${escapeHtml(item.group)}</small></button>`).join('')
      : '<p class="search-empty">Tidak ada hasil.</p>';
  }
  function chooseSearch(index) {
    const item = local.searchItems?.[index];
    if (!item) return;
    searchInput.value = '';
    searchResults.hidden = true;
    searchInput.blur();
    if (item.site) {
      hosting.openDetail(item.site);
      return;
    }
    navigate(item.page);
    if (item.intent) document.dispatchEvent(new CustomEvent('nusa:intent', { detail: item.intent }));
  }
  searchInput?.addEventListener('focus', () => {
    if (!local.sitesRequested && !hosting.state.sites.length) {
      local.sitesRequested = true;
      loadSites().then(() => { if (searchInput.value.trim()) renderSearch(); });
    }
  });
  searchInput?.addEventListener('input', renderSearch);
  searchInput?.addEventListener('keydown', (event) => {
    if (event.key === 'Enter') {
      event.preventDefault();
      chooseSearch(0);
    } else if (event.key === 'Escape') {
      searchInput.value = '';
      searchResults.hidden = true;
      searchInput.blur();
    }
  });
  searchResults?.addEventListener('mousedown', (event) => {
    const button = event.target.closest('[data-search-index]');
    if (!button) return;
    event.preventDefault();
    chooseSearch(Number(button.dataset.searchIndex));
  });
  searchInput?.addEventListener('blur', () => { window.setTimeout(() => { searchResults.hidden = true; }, 100); });
  document.addEventListener('keydown', (event) => {
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === 'k') {
      event.preventDefault();
      searchInput?.focus();
    }
  });

  // ---- Shared owner data ---------------------------------------------------
  async function loadOwnerOptions() {
    if (!isOwner()) return;
    try {
      const [packages, php] = await Promise.all([api('/api/packages'), api('/api/server/php')]);
      local.packages = packages.packages;
      local.packageUsage = packages.usage || {};
      local.phpVersions = php.versions || [];
    } catch {
      local.packages = local.packages.length ? local.packages : [{ name: 'default' }];
      local.phpVersions = local.phpVersions.length ? local.phpVersions : ['8.3'];
    }
    const packageOptions = (selected) => local.packages.map((plan) =>
      `<option value="${escapeHtml(plan.name)}"${plan.name === selected ? ' selected' : ''}>${escapeHtml(plan.name)}${plan.disk_mb ? ` · ${plan.disk_mb} MB` : ''}</option>`).join('');
    const phpOptions = (selected) => local.phpVersions.map((version) =>
      `<option value="${escapeHtml(version)}"${version === selected ? ' selected' : ''}>PHP ${escapeHtml(version)}</option>`).join('');
    $('#site-package').innerHTML = packageOptions('default');
    $('#site-php-version').innerHTML = phpOptions('8.3');
    const site = current();
    if (site) {
      $('#config-package').innerHTML = packageOptions(site.package);
      $('#config-php').innerHTML = phpOptions(site.php_version);
      $('#config-php').disabled = !site.php;
      $('#config-php-save').disabled = !site.php;
      const plan = local.packages.find((item) => item.name === site.package);
      $('#config-plan-hint').textContent = plan?.disk_mb
        ? `Paket ${plan.name}: disk ${plan.disk_mb} MB, ${plan.inodes.toLocaleString(LOCALE)} file, memori PHP ${plan.php_memory_mb} MB, ${plan.workers} worker, unggah ${plan.upload_mb} MB.`
        : '';
    }
  }

  // ---- Website list: suspend ---------------------------------------------
  async function toggleSuspend(name, button) {
    const site = siteByName(name);
    if (!site) return;
    const suspend = !site.suspended;
    const question = suspend
      ? `Tangguhkan ${site.domain}?\n\nPengunjung akan melihat halaman “Website sedang ditangguhkan”, PHP dan cron dihentikan. File dan database tetap aman.`
      : `Aktifkan kembali ${site.domain}?`;
    if (!window.confirm(question)) return;
    try {
      await withBusy(button, () => post('/api/site/config', { site: name, action: 'suspend', payload: { suspended: suspend } }));
      showToast(suspend ? `${site.domain} ditangguhkan.` : `${site.domain} diaktifkan kembali.`);
      await loadSites();
    } catch (error) {
      showToast(error.message);
    }
  }

  // ---- Suspend / activate page --------------------------------------------
  function renderStatePage() {
    const select = $('#state-site');
    const chosen = select.value;
    select.innerHTML = '<option value="">— Pilih website —</option>' + hosting.state.sites.map((site) =>
      `<option value="${escapeHtml(site.name)}"${site.name === chosen ? ' selected' : ''}>${escapeHtml(site.domain)}${site.suspended ? ' (ditangguhkan)' : ''}</option>`).join('');
    const site = siteByName(select.value);
    $('#state-card').hidden = !site;
    if (!site) return;
    $('#state-domain').textContent = site.domain;
    $('#state-pill').innerHTML = site.suspended ? `<span class="badge badge-danger">${icon('pause-circle')} Ditangguhkan</span>` : '<span class="badge badge-ok">● Aktif</span>';
    $('#state-explain').textContent = site.suspended
      ? 'Website ini sedang ditangguhkan: pengunjung melihat halaman pemberitahuan, PHP dan cron berhenti. Klik Aktifkan untuk menyalakannya kembali.'
      : 'Website ini aktif dan dapat diakses pengunjung. Klik Tangguhkan untuk mematikannya sementara.';
    const action = $('#state-action');
    action.dataset.suspend = site.name;
    action.className = `button ${site.suspended ? 'button-success' : 'button-danger'}`;
    action.innerHTML = site.suspended ? `${icon('play-circle')} Aktifkan website` : `${icon('pause-circle')} Tangguhkan website`;
  }
  $('#state-site')?.addEventListener('change', renderStatePage);
  document.addEventListener('nusa:sites', () => { if ($('#page-site-state.active')) renderStatePage(); });
  document.addEventListener('click', (event) => {
    const button = event.target.closest('button[data-suspend]');
    if (button) toggleSuspend(button.dataset.suspend, button);
    const tile = event.target.closest('[data-goto-tab]');
    if (tile) document.querySelector(`#site-detail .tab[data-tab="${tile.dataset.gotoTab}"]`)?.click();
    if (event.target.closest('#site-suspend-toggle')) toggleSuspend(hosting.state.detailSite, event.target.closest('button'));
  });

  // ---- Detail: overview ----------------------------------------------------
  function renderOverview(site) {
    const feature = { config: 'settings', rewrite: 'settings', ssl: 'ssl', db: 'database', sftp: 'files', logs: 'logs', cron: 'settings', git: 'settings', backup: 'backup' };
    const tiles = [
      ['domains', 'globe', 'Domain', `${site.aliases.length} alias · ${site.subdomains.length} subdomain`],
      ['config', 'sliders', 'Konfigurasi', site.php ? `PHP ${site.php_version} · ${site.package}` : `Statis · ${site.package}`],
      ['rewrite', 'route', 'Rewrite', `${site.redirects.length} redirect · front controller ${site.front_controller ? 'aktif' : 'mati'}`],
      ['ssl', 'lock', 'SSL', hosting.sslText(site)],
      ['db', 'database', 'Database', site.database || 'Belum ada'],
      ['sftp', 'key', 'SFTP', site.sftp_key_fingerprint ? 'Kunci aktif' : 'Belum ada kunci'],
      ['logs', 'file-text', 'Log', 'Akses, error, PHP, cron'],
      ['cron', 'clock', 'Cron', `${site.cron.length} job`],
      ['git', 'git-branch', 'Git', site.git ? `${site.git.branch}` : 'Belum terhubung'],
      ['backup', 'backup', 'Backup', site.backup ? (site.backup.schedule === 'daily' ? 'Harian' : 'Mingguan') : 'Manual'],
    ];
    $('#overview-tiles').innerHTML = tiles.filter(([tab]) => hosting.can(feature[tab] || '')).map(([tab, name, title, text]) =>
      `<button type="button" class="tile" data-goto-tab="${tab}"><span class="tile-icon">${icon(name)}</span><strong>${title}</strong><small>${escapeHtml(text)}</small></button>`).join('')
      + (hosting.can('files') ? `<button type="button" class="tile" id="overview-files"><span class="tile-icon">${icon('folder')}</span><strong>Manajer file</strong><small>public/ dan private/</small></button>` : '');
    $('#overview-files')?.addEventListener('click', () => $('#site-detail-files').click());
    $('#overview-values').innerHTML = `<div><span>Status</span><strong>${site.suspended ? 'Ditangguhkan' : 'Aktif'}</strong></div>
      <div><span>Akun Linux / SFTP</span><strong><code>${escapeHtml(site.name)}</code></strong></div>
      <div><span>Dibuat</span><strong>${formatDate(site.created_at)}</strong></div>
      <div><span>Alamat</span><strong><a class="text-link" href="${site.has_certificate ? 'https' : 'http'}://${escapeHtml(site.domain)}/" target="_blank" rel="noopener noreferrer">${escapeHtml(site.domain)} ↗</a></strong></div>`;
    const toggle = $('#site-suspend-toggle');
    toggle.textContent = site.suspended ? 'Aktifkan kembali website' : 'Tangguhkan website';
    toggle.className = `button ${site.suspended ? 'button-primary' : 'button-secondary'}`;
  }

  // ---- Detail: domains -----------------------------------------------------
  function renderSubdomains() {
    $('#subdomain-rows').innerHTML = local.subdomains.length ? local.subdomains.map((sub, index) =>
      `<tr><td>${escapeHtml(sub.host)}</td><td><code>public/${escapeHtml(sub.dir)}</code></td><td class="row-actions"><button class="button button-danger" type="button" data-remove-subdomain="${index}">Hapus</button></td></tr>`).join('')
      : '<tr><td class="empty-row" colspan="3">Belum ada subdomain.</td></tr>';
  }
  $('#subdomain-add').addEventListener('click', () => {
    const host = $('#subdomain-host').value.trim().toLowerCase();
    const dir = $('#subdomain-dir').value.trim().replace(/^\/+|\/+$/g, '') || host.split('.')[0];
    if (!host) return;
    local.subdomains.push({ host, dir });
    $('#subdomain-host').value = '';
    $('#subdomain-dir').value = '';
    renderSubdomains();
  });
  $('#subdomain-rows').addEventListener('click', (event) => {
    const button = event.target.closest('[data-remove-subdomain]');
    if (!button) return;
    local.subdomains.splice(Number(button.dataset.removeSubdomain), 1);
    renderSubdomains();
  });
  $('#hosts-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const aliases = $('#hosts-aliases').value.split(/[\s,]+/).filter(Boolean);
    run(event.target.querySelector('button[type="submit"]'), async () => {
      await configure('hosts', { aliases, subdomains: local.subdomains });
      await loadSites();
    }, 'Domain disimpan. Terbitkan ulang SSL untuk nama baru.');
  });

  // ---- Detail: config ------------------------------------------------------
  function renderRedirects() {
    $('#redirect-rows').innerHTML = local.redirects.length ? local.redirects.map((rule, index) =>
      `<tr><td><code>${escapeHtml(rule.from)}</code></td><td>${escapeHtml(rule.to)}</td><td>${rule.code}</td><td>${rule.prefix ? 'Ya' : '—'}</td>
       <td class="row-actions"><button class="button button-danger" type="button" data-remove-redirect="${index}">Hapus</button></td></tr>`).join('')
      : '<tr><td class="empty-row" colspan="5">Belum ada aturan redirect.</td></tr>';
  }
  $('#redirect-add').addEventListener('click', () => {
    const from = $('#redirect-from').value.trim();
    const to = $('#redirect-to').value.trim();
    if (!from || !to) return;
    local.redirects.push({ from: from.startsWith('/') ? from : `/${from}`, to, code: Number($('#redirect-code').value), prefix: $('#redirect-prefix').checked });
    $('#redirect-from').value = '';
    $('#redirect-to').value = '';
    $('#redirect-prefix').checked = false;
    renderRedirects();
  });
  $('#redirect-rows').addEventListener('click', (event) => {
    const button = event.target.closest('[data-remove-redirect]');
    if (!button) return;
    local.redirects.splice(Number(button.dataset.removeRedirect), 1);
    renderRedirects();
  });
  const REDIRECT_CODES = [301, 302, 307, 308];
  function serializeRewrite(redirects, front) {
    const lines = [`front-controller ${front ? 'on' : 'off'}`];
    redirects.forEach((rule) => {
      const from = rule.prefix ? `${rule.from.replace(/\/+$/, '')}/*` : rule.from;
      lines.push(`${rule.code} ${from} ${rule.to}`);
    });
    return `${lines.join('\n')}\n`;
  }
  function parseRewrite(text) {
    const redirects = [];
    let front;
    text.split('\n').forEach((raw, index) => {
      const line = raw.trim();
      if (!line || line.startsWith('#')) return;
      const parts = line.split(/\s+/);
      const fail = (message) => { throw new Error(`Baris ${index + 1}: ${message}`); };
      if (/^front[-_]controller$/i.test(parts[0])) {
        if (parts.length !== 2 || !/^(on|off)$/i.test(parts[1])) fail('tulis “front-controller on” atau “front-controller off”.');
        front = parts[1].toLowerCase() === 'on';
        return;
      }
      let code = 301;
      if (/^\d+$/.test(parts[0])) {
        code = Number(parts.shift());
        if (!REDIRECT_CODES.includes(code)) fail('kode harus 301, 302, 307, atau 308.');
      }
      if (parts.length !== 2) fail('format harus “KODE DARI KE”, mis. 301 /lama /baru.');
      let [from, to] = parts;
      if (!from.startsWith('/')) fail('DARI harus diawali “/”.');
      const prefix = from.endsWith('/*');
      if (prefix) from = from.slice(0, -2) || '/';
      if (from.includes('*')) fail('tanda * hanya boleh di akhir, mis. /blog/*.');
      redirects.push({ from, to, code, prefix });
    });
    return { redirects, front };
  }
  function rewriteMode() {
    return $('#rewrite-text-view').hidden ? 'form' : 'text';
  }
  function applyRewriteText() {
    const parsed = parseRewrite($('#rewrite-text').value);
    local.redirects = parsed.redirects;
    if (parsed.front !== undefined && !$('#rewrite-front').disabled) $('#rewrite-front').checked = parsed.front;
    renderRedirects();
  }
  function setRewriteMode(mode) {
    setError($('#rewrite-text-error'), '');
    if (mode === 'text') {
      $('#rewrite-text').value = serializeRewrite(local.redirects, $('#rewrite-front').checked);
    } else if (rewriteMode() === 'text') {
      try {
        applyRewriteText();
      } catch (error) {
        setError($('#rewrite-text-error'), error.message);
        return;
      }
    }
    $('#rewrite-text-view').hidden = mode !== 'text';
    $('#rewrite-form-view').hidden = mode === 'text';
    document.querySelectorAll('[data-rewrite-mode]').forEach((button) => {
      const active = button.dataset.rewriteMode === mode;
      button.classList.toggle('active', active);
      button.setAttribute('aria-pressed', String(active));
    });
  }
  document.querySelectorAll('[data-rewrite-mode]').forEach((button) => button.addEventListener('click', () => setRewriteMode(button.dataset.rewriteMode)));
  $('#rewrite-form').addEventListener('submit', (event) => {
    event.preventDefault();
    if (rewriteMode() === 'text') {
      try {
        applyRewriteText();
        setError($('#rewrite-text-error'), '');
      } catch (error) {
        setError($('#rewrite-text-error'), error.message);
        return;
      }
    }
    run(event.target.querySelector('button[type="submit"]'), async () => {
      await configure('rewrite', { redirects: local.redirects, front_controller: $('#rewrite-front').checked });
      await loadSites();
    }, 'Aturan redirect disimpan.');
  });
  $('#config-php-save').addEventListener('click', (event) => {
    const version = $('#config-php').value;
    if (!window.confirm(`Ganti PHP ke ${version}? Pool PHP website ini akan dimulai ulang.`)) return;
    run(event.target, async () => {
      await configure('php', { version });
      await loadSites();
    }, `PHP ${version} aktif.`);
  });
  $('#config-package-save').addEventListener('click', (event) => {
    const name = $('#config-package').value;
    run(event.target, async () => {
      await configure('package', { package: name });
      await loadSites();
    }, `Paket ${name} diterapkan.`);
  });

  // ---- Detail: PHP settings ------------------------------------------------
  async function loadPHPSettings() {
    const name = hosting.state.detailSite;
    const fields = $('#php-settings-fields');
    const hint = $('#php-settings-hint');
    if (!hosting.can('settings')) {
      $('#php-settings-form').hidden = true;
      return;
    }
    $('#php-settings-form').hidden = false;
    fields.hidden = true;
    hint.textContent = 'Memuat…';
    try {
      const info = await api(`/api/site/php?site=${encodeURIComponent(name)}`);
      if (name !== hosting.state.detailSite) return;
      if (!info.php) {
        hint.textContent = 'Website ini HTML statis, jadi tidak memakai PHP. Ganti versi PHP di atas untuk mengaktifkannya.';
        return;
      }
      local.phpInfo = info;
      hint.textContent = `PHP ${info.version} · paket ${info.package}. Nilai yang berlaku sekarang: memori ${info.effective.memory_mb} MB, unggah ${info.effective.upload_mb} MB, waktu eksekusi ${info.effective.max_execution} detik.`;
      const settings = info.settings || {};
      [['#php-memory', 'memory_mb'], ['#php-upload', 'upload_mb'], ['#php-exec', 'max_execution']].forEach(([selector, key]) => {
        const input = $(selector);
        input.value = settings[key] || '';
        input.placeholder = String(info.limits[key]);
        input.max = String(info.limits[key]);
      });
      $('#php-memory-hint').textContent = `Maks ${info.limits.memory_mb} MB (paket).`;
      $('#php-upload-hint').textContent = `Maks ${info.limits.upload_mb} MB (paket).`;
      $('#php-display-errors').checked = Boolean(settings.display_errors);
      $('#php-extensions').innerHTML = (info.extensions || []).length
        ? info.extensions.map((ext) => `<span class="chip">${escapeHtml(ext)}</span>`).join('')
        : '<span class="field-hint">Daftar ekstensi tidak tersedia.</span>';
      fields.hidden = false;
    } catch (error) {
      hint.textContent = error.message;
    }
  }
  $('#php-settings-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const number = (selector) => Number($(selector).value) || 0;
    const payload = { memory_mb: number('#php-memory'), upload_mb: number('#php-upload'), max_execution: number('#php-exec'), display_errors: $('#php-display-errors').checked };
    run(event.target.querySelector('button[type="submit"]'), () => configure('php-settings', payload), 'Pengaturan PHP disimpan.').then(loadPHPSettings);
  });
  $('#php-settings-reset').addEventListener('click', (event) => {
    if (!window.confirm('Kembalikan pengaturan PHP website ini ke bawaan paket?')) return;
    run(event.target, () => configure('php-settings', {}), 'Pengaturan PHP kembali ke bawaan.').then(loadPHPSettings);
  });

  // ---- Detail: delete database ---------------------------------------------
  $('#db-delete').addEventListener('click', async (event) => {
    const site = current();
    if (!site?.database) return;
    const answer = window.prompt(`Database ${site.database} akan dihapus permanen (website dibackup dulu).\nKetik domain ${site.domain} untuk konfirmasi:`);
    if (answer === null) return;
    if (answer.trim().toLowerCase() !== site.domain) {
      showToast('Domain tidak cocok. Database tidak dihapus.');
      return;
    }
    const result = await run(event.target, () => post('/api/databases', { action: 'delete', site: site.name, domain: site.domain }),
      (value) => `Database dihapus. Backup sebelumnya: ${value?.backup || '-'}`);
    if (result) await loadSites();
  });

  // ---- Detail: logs --------------------------------------------------------
  async function loadLogs(button) {
    const output = $('#log-output');
    output.textContent = 'Memuat…';
    try {
      const result = await withBusy(button, () => api(`/api/site/logs?site=${encodeURIComponent(hosting.state.detailSite)}&kind=${encodeURIComponent($('#log-kind').value)}`));
      output.textContent = result.text || 'Log kosong.';
      output.scrollTop = output.scrollHeight;
    } catch (error) {
      output.textContent = error.message;
    }
  }
  $('#log-refresh').addEventListener('click', (event) => loadLogs(event.target));
  $('#log-kind').addEventListener('change', () => loadLogs());

  // ---- Detail: cron --------------------------------------------------------
  function renderCron() {
    $('#cron-rows').innerHTML = local.cron.length ? local.cron.map((job, index) =>
      `<tr><td><code>${escapeHtml(job.schedule)}</code></td><td><code>${escapeHtml(job.command)}</code></td>
       <td class="row-actions"><button class="button button-danger" type="button" data-remove-cron="${index}">Hapus</button></td></tr>`).join('')
      : '<tr><td class="empty-row" colspan="3">Belum ada cron job.</td></tr>';
  }
  $('#cron-add').addEventListener('click', () => {
    const schedule = $('#cron-schedule').value.trim().replace(/\s+/g, ' ');
    const command = $('#cron-command').value.trim();
    if (!schedule || !command) return;
    local.cron.push({ schedule, command });
    $('#cron-schedule').value = '';
    $('#cron-command').value = '';
    renderCron();
  });
  $('#cron-rows').addEventListener('click', (event) => {
    const button = event.target.closest('[data-remove-cron]');
    if (!button) return;
    local.cron.splice(Number(button.dataset.removeCron), 1);
    renderCron();
  });
  $('#cron-form').addEventListener('submit', (event) => {
    event.preventDefault();
    run(event.target.querySelector('button[type="submit"]'), async () => {
      await configure('cron', { jobs: local.cron });
      await loadSites();
    }, 'Cron disimpan.');
  });

  // ---- Detail: git ---------------------------------------------------------
  function showGitOutput(text) {
    const output = $('#git-output');
    output.hidden = !text;
    output.textContent = text || '';
  }
  $('#git-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const repo = $('#git-repo').value.trim();
    if (!repo) {
      showToast('Isi alamat repositori, atau gunakan “Lepas repositori”.');
      return;
    }
    const dir = $('#git-dir').value.trim().replace(/^public\/?/, '').replace(/^\/+|\/+$/g, '');
    run(event.target.querySelector('button[type="submit"]'), async () => {
      await configure('git', { repo, branch: $('#git-branch').value.trim() || 'main', dir });
      await loadSites();
    }, 'Repositori disimpan. Klik “Deploy sekarang” untuk menarik isinya.');
  });
  $('#git-remove').addEventListener('click', (event) => {
    if (!window.confirm('Lepas repositori dari website ini? File yang sudah ada tidak dihapus.')) return;
    run(event.target, async () => {
      await configure('git', null);
      await loadSites();
    }, 'Repositori dilepas.');
  });
  $('#git-key').addEventListener('click', async (event) => {
    const result = await run(event.target, () => configure('git-key', null));
    if (result?.public_key) showGitOutput(`Tambahkan sebagai deploy key (read-only) di repositori:\n\n${result.public_key}`);
  });
  $('#git-deploy').addEventListener('click', async (event) => {
    showGitOutput('Menarik isi repositori…');
    const result = await run(event.target, () => configure('git-deploy', null), 'Deploy selesai.');
    showGitOutput(result ? (result.output || result.commit || 'Deploy selesai.') : 'Deploy gagal — lihat pesan kesalahan di atas.');
  });

  // ---- Detail: backups -----------------------------------------------------
  async function loadSiteBackups() {
    const name = hosting.state.detailSite;
    const rows = $('#site-backup-rows');
    rows.innerHTML = '<tr><td class="empty-row" colspan="4">Memuat…</td></tr>';
    try {
      const result = await api(`/api/site/backups?site=${encodeURIComponent(name)}`);
      if (name !== hosting.state.detailSite) return;
      const owner = isOwner();
      rows.innerHTML = result.backups?.length ? result.backups.map((backup) => `<tr>
        <td><code>${escapeHtml(backup.name)}</code></td><td>${humanBytes(backup.size)}</td><td>${formatDate(backup.created)}</td>
        <td class="row-actions"><a class="button button-secondary" href="/api/site/backups/download?site=${encodeURIComponent(name)}&name=${encodeURIComponent(backup.name)}" download>Unduh</a>
        ${owner ? `<button class="button button-secondary" type="button" data-backup-restore="${escapeHtml(backup.name)}">Pulihkan</button><button class="button button-danger" type="button" data-backup-delete="${escapeHtml(backup.name)}">Hapus</button>` : ''}</td></tr>`).join('')
        : '<tr><td class="empty-row" colspan="4">Belum ada arsip. Klik “Backup sekarang”.</td></tr>';
      $('#backup-schedule').value = result.policy?.schedule || '';
      $('#backup-keep').value = result.policy?.keep || result.keep || 3;
    } catch (error) {
      rows.innerHTML = `<tr><td class="empty-row" colspan="4">${escapeHtml(error.message)}</td></tr>`;
    }
  }
  $('#site-backup-now').addEventListener('click', async (event) => {
    await run(event.target, () => configure('backup-now', null), (backup) => `Backup ${backup?.name || ''} dibuat.`);
    loadSiteBackups();
  });
  $('#site-backup-rows').addEventListener('click', async (event) => {
    const restore = event.target.closest('[data-backup-restore]');
    const remove = event.target.closest('[data-backup-delete]');
    if (restore) {
      const site = current();
      const name = restore.dataset.backupRestore;
      if (!window.confirm(`Pulihkan ${site.domain} dari ${name}? File dan database saat ini diarsipkan dulu lalu ditimpa.`)) return;
      const database = Boolean(site.database) && window.confirm('Pulihkan database juga? (Batal = hanya file)');
      await run(restore, () => configure('backup-restore', null, { name, files: true, database }), (result) => `Pemulihan selesai. Arsip sebelumnya: ${result?.archive || '-'}`);
      await loadSites();
    }
    if (remove) {
      if (!window.confirm(`Hapus arsip ${remove.dataset.backupDelete}?`)) return;
      await run(remove, () => configure('backup-delete', null, { name: remove.dataset.backupDelete }), 'Arsip dihapus.');
      loadSiteBackups();
    }
  });
  $('#backup-policy-form').addEventListener('submit', (event) => {
    event.preventDefault();
    const schedule = $('#backup-schedule').value;
    const payload = schedule ? { schedule, keep: Number($('#backup-keep').value) } : null;
    run(event.target.querySelector('button[type="submit"]'), async () => {
      await configure('backup-policy', payload);
      await loadSites();
    }, schedule ? 'Jadwal backup disimpan.' : 'Backup terjadwal dimatikan.');
  });

  // ---- Detail events -------------------------------------------------------
  document.addEventListener('nusa:detail', (event) => {
    const site = event.detail;
    renderOverview(site);
    if (local.loadedFor !== site.name) {
      local.loadedFor = site.name;
      local.subdomains = site.subdomains.map((sub) => ({ ...sub }));
      local.redirects = site.redirects.map((rule) => ({ ...rule }));
      local.cron = site.cron.map((job) => ({ ...job }));
      $('#hosts-aliases').value = site.aliases.join(' ');
      $('#rewrite-front').checked = site.front_controller;
      $('#rewrite-front').disabled = !site.php;
      $('#git-repo').value = site.git?.repo || '';
      $('#git-branch').value = site.git?.branch || '';
      $('#git-dir').value = site.git?.dir || '';
      $('#log-output').textContent = 'Pilih jenis log lalu klik Muat.';
      showGitOutput('');
      renderSubdomains();
      renderRedirects();
      renderCron();
      $('#rewrite-text-view').hidden = true;
      $('#rewrite-form-view').hidden = false;
      document.querySelectorAll('[data-rewrite-mode]').forEach((button) => {
        button.classList.toggle('active', button.dataset.rewriteMode === 'form');
        button.setAttribute('aria-pressed', String(button.dataset.rewriteMode === 'form'));
      });
    }
    loadOwnerOptions();
  });
  document.addEventListener('nusa:tab', (event) => {
    const { tab } = event.detail;
    if (tab === 'backup') loadSiteBackups();
    if (tab === 'logs') loadLogs();
    if (tab === 'config') {
      loadOwnerOptions();
      loadPHPSettings();
    }
  });
  document.addEventListener('nusa:sites', () => {
    if (!hosting.state.detailSite) local.loadedFor = '';
  });

  // ---- Packages page -------------------------------------------------------
  async function loadPackages() {
    await loadOwnerOptions();
    const rows = $('#package-rows');
    rows.innerHTML = local.packages.map((plan) => `<tr>
      <td><strong>${escapeHtml(plan.name)}</strong>${plan.name === 'default' ? '<small class="cell-sub">bawaan</small>' : ''}</td>
      <td>${plan.disk_mb} MB</td><td>${(plan.inodes || 0).toLocaleString(LOCALE)}</td><td>${plan.php_memory_mb} MB</td><td>${plan.workers}</td><td>${plan.upload_mb} MB</td>
      <td>${local.packageUsage?.[plan.name] || 0} website</td>
      <td class="row-actions">${plan.name === 'default' ? '' : `<button class="button button-secondary" type="button" data-package-edit="${escapeHtml(plan.name)}">Ubah</button><button class="button button-danger" type="button" data-package-delete="${escapeHtml(plan.name)}">Hapus</button>`}</td></tr>`).join('');
  }
  const customPackages = () => local.packages.filter((plan) => plan.name !== 'default');
  async function savePackages(packages, button) {
    await withBusy(button, () => api('/api/packages', { method: 'PUT', body: JSON.stringify({ packages }) }));
    await loadPackages();
  }
  function resetPackageForm() {
    $('#package-form').reset();
    $('#package-name').readOnly = false;
    $('#package-form-title').textContent = 'Tambah paket';
    $('#package-cancel').hidden = true;
    local.editingPackage = '';
  }
  $('#package-cancel').addEventListener('click', resetPackageForm);
  $('#package-form').addEventListener('submit', async (event) => {
    event.preventDefault();
    setError($('#package-error'), '');
    const plan = {
      name: $('#package-name').value.trim(),
      disk_mb: Number($('#package-disk').value),
      inodes: Number($('#package-inodes').value),
      php_memory_mb: Number($('#package-memory').value),
      workers: Number($('#package-workers').value),
      upload_mb: Number($('#package-upload').value),
    };
    const others = customPackages().filter((item) => item.name !== (local.editingPackage || plan.name));
    try {
      await savePackages([...others, plan], event.target.querySelector('button[type="submit"]'));
      showToast(`Paket ${plan.name} disimpan.`);
      resetPackageForm();
    } catch (error) {
      setError($('#package-error'), error.message);
    }
  });
  $('#package-rows').addEventListener('click', async (event) => {
    const edit = event.target.closest('[data-package-edit]');
    const remove = event.target.closest('[data-package-delete]');
    if (edit) {
      const plan = local.packages.find((item) => item.name === edit.dataset.packageEdit);
      if (!plan) return;
      local.editingPackage = plan.name;
      $('#package-name').value = plan.name;
      $('#package-name').readOnly = true;
      $('#package-disk').value = plan.disk_mb;
      $('#package-inodes').value = plan.inodes;
      $('#package-memory').value = plan.php_memory_mb;
      $('#package-workers').value = plan.workers;
      $('#package-upload').value = plan.upload_mb;
      $('#package-form-title').textContent = `Ubah paket ${plan.name}`;
      $('#package-cancel').hidden = false;
      $('#package-name').focus();
    }
    if (remove) {
      const name = remove.dataset.packageDelete;
      if (!window.confirm(`Hapus paket ${name}?`)) return;
      try {
        await savePackages(customPackages().filter((item) => item.name !== name), remove);
        showToast(`Paket ${name} dihapus.`);
      } catch (error) {
        showToast(error.message);
      }
    }
  });

  // ---- Server pages --------------------------------------------------------
  async function loadProcesses() {
    try {
      const result = await api('/api/server/processes');
      $('#process-rows').innerHTML = (result.processes || []).map((process) => `<tr>
        <td>${process.pid}</td><td>${escapeHtml(process.user)}</td><td>${process.cpu.toFixed(1)}</td><td>${process.memory.toFixed(1)}</td>
        <td>${humanBytes(process.rss_kb * 1024)}</td><td>${escapeHtml(process.elapsed)}</td><td><code class="cell-command">${escapeHtml(process.command)}</code></td></tr>`).join('');
    } catch (error) {
      $('#process-rows').innerHTML = `<tr><td class="empty-row" colspan="7">${escapeHtml(error.message)}</td></tr>`;
    }
  }
  $('#processes-refresh').addEventListener('click', loadProcesses);

  async function loadPHPPage() {
    await loadOwnerOptions();
    const usage = {};
    hosting.state.sites.filter((site) => site.php).forEach((site) => { usage[site.php_version] = (usage[site.php_version] || 0) + 1; });
    $('#php-rows').innerHTML = local.phpVersions.length ? local.phpVersions.map((version) => `<tr>
      <td><strong>PHP ${escapeHtml(version)}</strong>${version === '8.3' ? '<small class="cell-sub">bawaan</small>' : ''}</td>
      <td><span class="status-pill">Terpasang</span></td><td>${usage[version] || 0} website</td></tr>`).join('')
      : '<tr><td class="empty-row" colspan="3">Tidak dapat membaca versi PHP.</td></tr>';
  }

  async function loadServiceControls() {
    const rows = $('#service-control-rows');
    try {
      const result = await api('/api/server/services');
      const label = { start: 'Jalankan', stop: 'Hentikan', restart: 'Mulai ulang' };
      rows.innerHTML = (result.services || []).map((service) => `<tr>
        <td><strong>${escapeHtml(service.unit)}</strong><small class="cell-sub">${escapeHtml(service.description || '')}</small></td>
        <td><span class="status-pill ${service.active === 'active' ? '' : 'state-offline'}">${escapeHtml(service.active)} · ${escapeHtml(service.sub)}</span></td>
        <td>${escapeHtml(service.enabled || '—')}</td>
        <td class="row-actions">${(service.actions || []).length ? service.actions.map((action) =>
    `<button class="button ${action === 'stop' ? 'button-danger' : 'button-secondary'}" type="button" data-service-unit="${escapeHtml(service.unit)}" data-service-action="${action}">${label[action] || action}</button>`).join('') : '<span class="muted-text">Hanya baca</span>'}</td></tr>`).join('')
        + (result.active_php_pools !== undefined ? `<tr><td><strong>Pool PHP-FPM website</strong><small class="cell-sub">nusapanel-fpm@*</small></td><td><span class="status-pill">${result.active_php_pools} aktif</span></td><td>—</td><td class="row-actions"><span class="muted-text">Dikelola per website</span></td></tr>` : '');
    } catch (error) {
      rows.innerHTML = `<tr><td class="empty-row" colspan="4">${escapeHtml(error.message)}</td></tr>`;
    }
  }
  $('#service-control-rows').addEventListener('click', async (event) => {
    const button = event.target.closest('[data-service-action]');
    if (!button) return;
    const { serviceUnit: unit, serviceAction: action } = button.dataset;
    if (!window.confirm(`${action} ${unit}?`)) return;
    try {
      await withBusy(button, () => post('/api/server/services', { unit, action }));
      showToast(`${unit}: ${action} dikirim.`);
    } catch (error) {
      showToast(error.message);
    }
    loadServiceControls();
  });

  // ---- Menu shortcuts (hub tiles) -----------------------------------------
  function focusLater(selector) {
    // Wait until the hash navigation triggered by the tile click has settled.
    window.setTimeout(() => {
      const element = $(selector);
      element?.scrollIntoView?.({ behavior: 'smooth', block: 'center' });
      element?.focus?.({ preventScroll: true });
    }, 120);
  }
  document.addEventListener('nusa:intent', (event) => {
    const intent = event.detail;
    if (intent === 'db-create') showToast('Klik “Buat database” pada baris website yang belum punya database.');
    if (intent === 'team-create') focusLater('#team-username');
    if (intent === 'package-create') {
      resetPackageForm();
      focusLater('#package-name');
    }
    if (intent === 'tls-host') {
      const advanced = $('#ssl-advanced');
      if (advanced) advanced.open = true;
      focusLater('#ssl-advanced');
    }
  });

  // ---- Backup overview page ------------------------------------------------
  function renderBackupOverview() {
    const sites = hosting.state.sites;
    $('#site-backup-overview').innerHTML = sites.length ? sites.map((site) => `<tr>
      <td>${escapeHtml(site.domain)}</td>
      <td>${site.backup ? (site.backup.schedule === 'daily' ? 'Harian' : 'Mingguan') : '<span class="status-pill state-offline">Manual</span>'}</td>
      <td>${site.backup ? `${site.backup.keep} backup terakhir` : '—'}</td>
      <td class="row-actions"><button class="button button-primary" type="button" data-backup-now="${escapeHtml(site.name)}">Backup sekarang</button><button class="button button-secondary" type="button" data-manage="${escapeHtml(site.name)}" data-open-tab="backup">Jadwal &amp; pulihkan</button></td>
    </tr>`).join('') : '<tr><td class="empty-row" colspan="4">Belum ada website terkelola.</td></tr>';
  }
  $('#site-backup-overview').addEventListener('click', async (event) => {
    const button = event.target.closest('[data-backup-now]');
    if (!button) return;
    try {
      const backup = await withBusy(button, () => post('/api/site/config', { site: button.dataset.backupNow, action: 'backup-now', payload: null }));
      showToast(`Backup ${backup?.name || ''} dibuat.`);
    } catch (error) {
      showToast(error.message);
    }
  });

  // ---- Dashboard counters & sidebar IP ------------------------------------
  function renderSiteCounts() {
    const sites = hosting.state.sites;
    $('#count-sites').textContent = String(sites.length);
    if (sites.length) $('#website-count').textContent = String(sites.length);
    $('#count-databases').textContent = String(sites.filter((site) => site.database).length);
  }
  async function loadOwnerCounts() {
    try {
      const [users] = await Promise.all([api('/api/users'), loadOwnerOptions()]);
      $('#count-users').textContent = String(users.users.length);
      $('#count-packages').textContent = String(local.packages.length);
    } catch { /* counters stay "—" */ }
  }
  document.addEventListener('nusa:sites', () => {
    renderSiteCounts();
    if ($('#page-site-backups.active')) renderBackupOverview();
  });
  $('#sidebar-ip').addEventListener('click', async () => {
    const ip = $('#sidebar-ip').textContent.trim();
    try {
      await navigator.clipboard.writeText(ip);
      showToast(`IP ${ip} disalin.`);
    } catch {
      showToast(`IP server: ${ip}`);
    }
  });

  document.addEventListener('nusa:page', (event) => {
    const page = event.detail;
    window.clearInterval(local.processTimer);
    local.processTimer = undefined;
    if (!isOwner()) return;
    if (page === 'packages') loadPackages();
    if (page === 'dashboard') loadOwnerCounts();
    if (page === 'site-backups') renderBackupOverview();
    if (page === 'site-state') loadSites().then(renderStatePage);
    if (page === 'site-create') loadOwnerOptions();
    if (page === 'php') loadPHPPage();
    if (page === 'services') loadServiceControls();
    if (page === 'websites') loadOwnerOptions();
    if (page === 'processes') {
      loadProcesses();
      local.processTimer = window.setInterval(() => {
        if (document.querySelector('#page-processes.active') && !document.hidden) loadProcesses();
      }, 5000);
    }
  });
})();
