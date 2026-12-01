(() => {
  'use strict';

  const state = {
    profiles: [],
    selectedId: null,
    activeTab: 'configs',
    activeSubtab: 'toml',
    isDirty: false,
    info: null,
    options: null,
  };

  const SNIPPETS = {
    tcp: `\n[[proxies]]\nname = "dsm-web"\ntype = "tcp"\nlocalIP = "127.0.0.1"\nlocalPort = 5000\nremotePort = 15000\n`,
    udp: `\n[[proxies]]\nname = "nas-udp"\ntype = "udp"\nlocalIP = "127.0.0.1"\nlocalPort = 53\nremotePort = 10053\n`,
    http: `\n[[proxies]]\nname = "web-http"\ntype = "http"\nlocalIP = "127.0.0.1"\nlocalPort = 5000\ncustomDomains = ["nas.example.com"]\n`,
    https: `\n[[proxies]]\nname = "web-https"\ntype = "https"\nlocalIP = "127.0.0.1"\nlocalPort = 5001\ncustomDomains = ["nas.example.com"]\n`,
    stcp: `\n[[proxies]]\nname = "secret-ssh"\ntype = "stcp"\nsecretKey = "change-this-secret"\nlocalIP = "127.0.0.1"\nlocalPort = 22\n`,
  };

  const $ = (id) => document.getElementById(id);

  function toast(msg, type = 'info') {
    const el = document.createElement('div');
    el.className = `toast ${type}`;
    el.textContent = msg;
    $('toast-container').appendChild(el);
    setTimeout(() => el.remove(), 3200);
  }

  let synoToken = '';
  let synoTokenPromise = null;

  async function getSynoToken() {
    if (synoToken) return synoToken;
    try {
      const parentTok = window.parent?.SYNO?.SDS?.Session?.synoToken;
      if (parentTok) {
        synoToken = parentTok;
        return synoToken;
      }
    } catch (_) {}
    if (!synoTokenPromise) {
      synoTokenPromise = fetch('/webman/login.cgi', { credentials: 'same-origin' })
        .then((r) => (r.ok ? r.json() : {}))
        .then((d) => {
          if (d && d.SynoToken) synoToken = d.SynoToken;
          return synoToken;
        })
        .catch(() => '');
    }
    return synoTokenPromise;
  }

  function isDsmHosted() {
    return location.pathname.includes('/webman/3rdparty/') || location.pathname.includes('index.html');
  }

  async function api(url, opts = {}) {
    const headers = Object.assign({}, opts.headers || {});
    let targetUrl = url;
    if (isDsmHosted()) {
      const tok = await getSynoToken();
      if (tok) headers['X-Syno-Token'] = tok;
      const cgiBase = location.pathname.includes('/web/') ? '../api.cgi' : 'api.cgi';
      targetUrl = `${cgiBase}?_path=${encodeURIComponent(url)}${tok ? '&SynoToken=' + encodeURIComponent(tok) : ''}`;
    }
    const res = await fetch(targetUrl, {
      ...opts,
      headers,
      credentials: 'same-origin',
    });
    let data = {};
    try {
      data = await res.json();
    } catch (_) {}
    if (!res.ok) {
      throw new Error(data.error || `请求失败 (${res.status})`);
    }
    return data;
  }

  function formatUptime(sec) {
    if (!sec || sec <= 0) return '';
    const d = Math.floor(sec / 86400);
    const h = Math.floor((sec % 86400) / 3600);
    const m = Math.floor((sec % 3600) / 60);
    const s = sec % 60;
    if (d > 0) return `${d}天 ${h}小时`;
    if (h > 0) return `${h}小时 ${m}分`;
    if (m > 0) return `${m}分 ${s}秒`;
    return `${s}秒`;
  }

  function statusLabel(st) {
    if (!st) return '已停止';
    switch (st.state) {
      case 'running': {
        const up = formatUptime(st.uptimeSec);
        return `运行中 (PID ${st.pid}${up ? ' · ' + up : ''})`;
      }
      case 'restarting':
        return `自动重启中 (第 ${st.restartCount} 次)`;
      case 'error':
        return '异常停止';
      default:
        return '已停止';
    }
  }

  function escapeHtml(str) {
    return String(str ?? '')
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;');
  }

  function setDirty(dirty) {
    state.isDirty = dirty;
    $('dirty-badge').classList.toggle('hidden', !dirty);
  }

  function getSelected() {
    return state.profiles.find((p) => p.id === state.selectedId) || null;
  }

  function renderProfileList() {
    const ul = $('profile-list');
    ul.innerHTML = '';

    let runningCount = 0;
    for (const p of state.profiles) {
      if (p.status?.state === 'running') runningCount++;
      const li = document.createElement('li');
      li.className = 'profile-item' + (p.id === state.selectedId ? ' active' : '');
      const st = p.status?.state || 'stopped';
      const server = p.summary?.serverAddr
        ? `${p.summary.serverAddr}${p.summary.serverPort ? ':' + p.summary.serverPort : ''}`
        : '未配置服务器';
      const proxyCnt = p.summary?.proxies?.length || 0;

      li.innerHTML = `
        <span class="status-dot ${st}"></span>
        <div class="profile-item-info">
          <div class="profile-item-name">${escapeHtml(p.name)}</div>
          <div class="profile-item-sub">${escapeHtml(server)}</div>
        </div>
        <span class="profile-item-badge" title="代理数量">${proxyCnt}</span>
      `;
      li.addEventListener('click', () => selectProfile(p.id));
      ul.appendChild(li);
    }

    $('running-summary').textContent = `运行中: ${runningCount} / ${state.profiles.length}`;
    syncLogProfileSelect();
  }

  function syncLogProfileSelect() {
    const sel = $('log-profile-select');
    const prev = sel.value || state.selectedId;
    sel.innerHTML = '';
    for (const p of state.profiles) {
      const opt = document.createElement('option');
      opt.value = p.id;
      opt.textContent = `${p.name} (${p.status?.state === 'running' ? '运行中' : '已停止'})`;
      sel.appendChild(opt);
    }
    if (prev && state.profiles.some((p) => p.id === prev)) {
      sel.value = prev;
    }
  }

  function renderDetail(forceEditorReload = false) {
    const p = getSelected();
    if (!p) {
      $('empty-state').classList.remove('hidden');
      $('detail-view').classList.add('hidden');
      return;
    }
    $('empty-state').classList.add('hidden');
    $('detail-view').classList.remove('hidden');

    const st = p.status?.state || 'stopped';
    const isRunning = st === 'running' || st === 'restarting';

    if (forceEditorReload || !state.isDirty) {
      $('edit-name').value = p.name;
      $('toml-editor').value = p.content || '';
      setDirty(false);
    }

    $('chk-autostart').checked = !!p.autoStart;

    const dot = $('detail-dot');
    dot.className = `status-dot ${st}`;
    $('detail-status-text').textContent = statusLabel(p.status);

    const serverAddr = p.summary?.serverAddr
      ? `${p.summary.serverAddr}${p.summary.serverPort ? ':' + p.summary.serverPort : ''}`
      : '未配置';
    $('detail-server').textContent = serverAddr;
    $('detail-protocol').textContent = (p.summary?.protocol || 'tcp').toUpperCase();

    const proxies = p.summary?.proxies || [];
    $('detail-proxy-count').textContent = String(proxies.length);
    $('subtab-proxy-cnt').textContent = String(proxies.length);

    const errBanner = $('detail-error');
    if (p.status?.lastError && st !== 'running') {
      errBanner.textContent = p.status.lastError;
      errBanner.classList.remove('hidden');
    } else {
      errBanner.classList.add('hidden');
    }

    const btnToggle = $('btn-toggle-run');
    if (isRunning) {
      btnToggle.textContent = '停止';
      btnToggle.className = 'btn btn-danger';
    } else {
      btnToggle.textContent = '启动';
      btnToggle.className = 'btn btn-success';
    }

    renderProxyTable(proxies);
  }

  function renderProxyTable(proxies) {
    const tbody = $('proxy-table-body');
    if (!proxies.length) {
      tbody.innerHTML = `<tr><td colspan="7" style="text-align:center;color:#94a3b8;padding:24px;">当前 TOML 中未检测到 [[proxies]] 代理项</td></tr>`;
      return;
    }
    tbody.innerHTML = proxies
      .map((px) => {
        const domains = [
          ...(px.customDomains || []),
          ...(px.subdomain ? [px.subdomain] : []),
        ].join(', ');
        return `
          <tr>
            <td><strong>${escapeHtml(px.name || '-')}</strong></td>
            <td><span class="protocol-badge">${escapeHtml(px.type || 'tcp')}</span></td>
            <td><code>${escapeHtml(px.localIP || '127.0.0.1')}</code></td>
            <td><code>${escapeHtml(px.localPort || '-')}</code></td>
            <td><code>${escapeHtml(px.remotePort || '-')}</code></td>
            <td>${escapeHtml(domains || '-')}</td>
            <td>${escapeHtml(px.plugin || '-')}</td>
          </tr>
        `;
      })
      .join('');
  }

  function selectProfile(id) {
    if (id === state.selectedId) return;
    if (state.isDirty) {
      if (!confirm('当前配置有未保存的修改，切换将丢弃未保存内容，确定继续吗？')) {
        return;
      }
    }
    state.selectedId = id;
    $('verify-result').classList.add('hidden');
    renderProfileList();
    renderDetail(true);
    if (state.activeSubtab === 'inline-logs') {
      loadInlineLogs();
    }
  }

  async function loadProfiles(forceEditorReload = false) {
    try {
      const list = await api('/api/profiles');
      state.profiles = list;
      if (!state.selectedId || !list.some((p) => p.id === state.selectedId)) {
        state.selectedId = list.length ? list[0].id : null;
        forceEditorReload = true;
      }
      renderProfileList();
      renderDetail(forceEditorReload);
    } catch (e) {
      console.error('loadProfiles error:', e);
    }
  }

  async function loadInfo() {
    try {
      const info = await api('/api/info');
      state.info = info;
      $('header-frpc-ver').textContent = info.frpcVersion ? `frpc ${info.frpcVersion}` : 'frpc 未就绪';
      $('opt-frpc-ver').textContent = info.frpcVersion || info.frpcError || '未知';
      $('opt-frpc-path').textContent = info.frpcBin || '-';
      $('opt-frpc-source').textContent = info.isCustomBin ? '用户自定义上传' : '套件内置官方版本';
      $('btn-reset-frpc').classList.toggle('hidden', !info.isCustomBin);

      $('about-app-ver').textContent = `v${info.appVersion}`;
      $('about-frpc-ver').textContent = info.frpcVersion || info.frpcError || '-';
      $('about-arch').textContent = `${info.os}/${info.arch}`;
      $('about-host').textContent = info.hostname || '-';
      $('about-datadir').textContent = info.dataDir || '-';
    } catch (e) {
      console.error('loadInfo error:', e);
    }
  }

  async function loadOptions() {
    try {
      const opts = await api('/api/options');
      state.options = opts;
      $('opt-autorestart').checked = !!opts.autoRestart;
      $('opt-restart-delay').value = opts.restartDelayMs || 5000;
      $('opt-max-logs').value = opts.maxLogLines || 500;
    } catch (e) {
      console.error('loadOptions error:', e);
    }
  }

  async function saveCurrent(restart = false) {
    const p = getSelected();
    if (!p) return;
    const name = $('edit-name').value.trim();
    const content = $('toml-editor').value;
    const autoStart = $('chk-autostart').checked;
    if (!name) {
      toast('配置名称不能为空', 'error');
      return;
    }
    try {
      const updated = await api(`/api/profiles/${p.id}`, {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ name, content, autoStart, restart }),
      });
      const idx = state.profiles.findIndex((x) => x.id === p.id);
      if (idx >= 0) state.profiles[idx] = updated;
      setDirty(false);
      renderProfileList();
      renderDetail(true);
      toast(restart ? '配置已保存并重启生效' : '配置已保存', 'success');
    } catch (e) {
      toast(e.message, 'error');
    }
  }

  async function loadInlineLogs() {
    const p = getSelected();
    if (!p) return;
    try {
      const data = await api(`/api/profiles/${p.id}/logs`);
      const box = $('inline-log-box');
      box.textContent = (data.lines || []).join('\n') || '暂无日志输出';
      if ($('chk-inline-autoscroll').checked) {
        box.scrollTop = box.scrollHeight;
      }
    } catch (_) {}
  }

  async function loadGlobalLogs() {
    const id = $('log-profile-select').value;
    if (!id) {
      $('global-log-box').textContent = '暂无配置';
      return;
    }
    try {
      const data = await api(`/api/profiles/${id}/logs`);
      const box = $('global-log-box');
      box.textContent = (data.lines || []).join('\n') || '暂无日志输出';
      if ($('chk-log-autoscroll').checked) {
        box.scrollTop = box.scrollHeight;
      }
    } catch (_) {}
  }

  function bindEvents() {
    // Main Tabs
    document.querySelectorAll('.tab-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        const tab = btn.dataset.tab;
        state.activeTab = tab;
        document.querySelectorAll('.tab-btn').forEach((b) => b.classList.toggle('active', b === btn));
        document.querySelectorAll('.tab-panel').forEach((p) => p.classList.toggle('active', p.id === `tab-${tab}`));
        if (tab === 'logs') loadGlobalLogs();
        if (tab === 'options') { loadOptions(); loadInfo(); }
        if (tab === 'about') loadInfo();
      });
    });

    // Subtabs
    document.querySelectorAll('.subtab-btn').forEach((btn) => {
      btn.addEventListener('click', () => {
        const sub = btn.dataset.subtab;
        state.activeSubtab = sub;
        document.querySelectorAll('.subtab-btn').forEach((b) => b.classList.toggle('active', b === btn));
        document.querySelectorAll('.subtab-panel').forEach((p) => p.classList.toggle('active', p.id === `subtab-${sub}`));
        $('editor-toolbar').classList.toggle('hidden', sub !== 'toml');
        if (sub === 'inline-logs') loadInlineLogs();
      });
    });

    // Editor dirty tracking + Tab key + Ctrl+S
    const editor = $('toml-editor');
    editor.addEventListener('input', () => setDirty(true));
    $('edit-name').addEventListener('input', () => setDirty(true));

    editor.addEventListener('keydown', (e) => {
      if (e.key === 'Tab') {
        e.preventDefault();
        const start = editor.selectionStart;
        const end = editor.selectionEnd;
        editor.value = editor.value.substring(0, start) + '  ' + editor.value.substring(end);
        editor.selectionStart = editor.selectionEnd = start + 2;
        setDirty(true);
      }
    });

    document.addEventListener('keydown', (e) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 's') {
        if (state.activeTab === 'configs' && getSelected()) {
          e.preventDefault();
          saveCurrent(false);
        }
      }
    });

    // Snippet insert
    $('snippet-select').addEventListener('change', (e) => {
      const key = e.target.value;
      if (!key || !SNIPPETS[key]) return;
      editor.value = editor.value.replace(/\s*$/, '') + '\n' + SNIPPETS[key];
      editor.scrollTop = editor.scrollHeight;
      setDirty(true);
      e.target.value = '';
    });

    // Save / Save & Restart
    $('btn-save').addEventListener('click', () => saveCurrent(false));
    $('btn-save-restart').addEventListener('click', () => saveCurrent(true));

    // Verify TOML
    $('btn-verify').addEventListener('click', async () => {
      const box = $('verify-result');
      box.className = 'verify-result';
      box.textContent = '正在调用 frpc verify 校验...';
      box.classList.remove('hidden');
      try {
        const res = await api('/api/verify', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ content: editor.value }),
        });
        box.className = `verify-result ${res.ok ? 'ok' : 'err'}`;
        box.textContent = (res.ok ? '✓ 校验通过: ' : '✕ 语法错误: ') + res.output;
      } catch (e) {
        box.className = 'verify-result err';
        box.textContent = '✕ 校验失败: ' + e.message;
      }
    });

    // Export TOML
    $('btn-export').addEventListener('click', () => {
      const p = getSelected();
      if (!p) return;
      const blob = new Blob([editor.value], { type: 'text/plain;charset=utf-8' });
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = `${(p.name || 'frpc').replace(/[^\w\u4e00-\u9fa5.-]/g, '_')}.toml`;
      a.click();
      URL.revokeObjectURL(a.href);
    });

    // Copy server address
    $('btn-copy-server').addEventListener('click', async () => {
      const txt = $('detail-server').textContent;
      if (!txt || txt === '未配置') return;
      try {
        await navigator.clipboard.writeText(txt);
        toast('已复制服务器地址', 'success');
      } catch (_) {
        toast('复制失败，请手动复制', 'error');
      }
    });

    // Start / Stop toggle
    $('btn-toggle-run').addEventListener('click', async () => {
      const p = getSelected();
      if (!p) return;
      const isRunning = p.status?.state === 'running' || p.status?.state === 'restarting';
      try {
        if (!isRunning && state.isDirty) {
          await saveCurrent(false);
        }
        await api(`/api/profiles/${p.id}/${isRunning ? 'stop' : 'start'}`, { method: 'POST' });
        toast(isRunning ? '已停止' : '已启动', 'success');
        await loadProfiles(false);
        if (state.activeSubtab === 'inline-logs') setTimeout(loadInlineLogs, 400);
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // Restart
    $('btn-restart').addEventListener('click', async () => {
      const p = getSelected();
      if (!p) return;
      try {
        if (state.isDirty) {
          await saveCurrent(true);
          return;
        }
        await api(`/api/profiles/${p.id}/restart`, { method: 'POST' });
        toast('已重启', 'success');
        await loadProfiles(false);
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // Auto-start checkbox immediate save
    $('chk-autostart').addEventListener('change', async (e) => {
      const p = getSelected();
      if (!p) return;
      try {
        await api(`/api/profiles/${p.id}`, {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ autoStart: e.target.checked }),
        });
        toast(e.target.checked ? '已开启开机自启' : '已关闭开机自启', 'success');
        await loadProfiles(false);
      } catch (err) {
        toast(err.message, 'error');
      }
    });

    // Batch Start / Stop All
    $('btn-start-all').addEventListener('click', async () => {
      try {
        await api('/api/batch/start-all', { method: 'POST' });
        toast('已触发全部启动', 'success');
        await loadProfiles(false);
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    $('btn-stop-all').addEventListener('click', async () => {
      try {
        await api('/api/batch/stop-all', { method: 'POST' });
        toast('已全部停止', 'success');
        await loadProfiles(false);
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // New Profile Modal
    const openModal = () => {
      $('new-profile-name').value = '';
      $('new-profile-autostart').checked = true;
      $('modal-new').classList.remove('hidden');
      $('new-profile-name').focus();
    };
    const closeModal = () => $('modal-new').classList.add('hidden');

    $('btn-new-profile').addEventListener('click', openModal);
    $('btn-close-modal').addEventListener('click', closeModal);
    $('btn-cancel-modal').addEventListener('click', closeModal);
    $('modal-new').addEventListener('click', (e) => {
      if (e.target === $('modal-new')) closeModal();
    });
    $('new-profile-name').addEventListener('keydown', (e) => {
      if (e.key === 'Enter') $('btn-confirm-new').click();
    });
    $('btn-confirm-new').addEventListener('click', async () => {
      const name = $('new-profile-name').value.trim();
      const autoStart = $('new-profile-autostart').checked;
      if (!name) {
        toast('请输入配置名称', 'error');
        return;
      }
      try {
        const created = await api('/api/profiles', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name, content: '', autoStart }),
        });
        closeModal();
        state.selectedId = created.id;
        await loadProfiles(true);
        toast('配置已创建', 'success');
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // Import TOML
    $('btn-import-toml').addEventListener('click', () => $('import-file-input').click());
    $('import-file-input').addEventListener('change', async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      e.target.value = '';
      try {
        const content = await file.text();
        const name = file.name.replace(/\.(toml|ini|txt)$/i, '') || '导入配置';
        const created = await api('/api/profiles', {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({ name, content, autoStart: false }),
        });
        state.selectedId = created.id;
        await loadProfiles(true);
        toast(`已导入配置: ${name}`, 'success');
      } catch (err) {
        toast(err.message, 'error');
      }
    });

    // Delete Profile
    $('btn-delete-profile').addEventListener('click', async () => {
      const p = getSelected();
      if (!p) return;
      if (!confirm(`确定要停止并删除配置「${p.name}」吗？此操作不可撤销。`)) return;
      try {
        await api(`/api/profiles/${p.id}`, { method: 'DELETE' });
        state.selectedId = null;
        setDirty(false);
        await loadProfiles(true);
        toast('已删除配置', 'success');
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // Logs controls
    $('btn-inline-refresh-log').addEventListener('click', loadInlineLogs);
    $('btn-inline-clear-log').addEventListener('click', async () => {
      const p = getSelected();
      if (!p) return;
      await api(`/api/profiles/${p.id}/logs`, { method: 'DELETE' });
      loadInlineLogs();
      toast('日志已清空', 'success');
    });

    $('log-profile-select').addEventListener('change', loadGlobalLogs);
    $('btn-refresh-log').addEventListener('click', loadGlobalLogs);
    $('btn-clear-log').addEventListener('click', async () => {
      const id = $('log-profile-select').value;
      if (!id) return;
      await api(`/api/profiles/${id}/logs`, { method: 'DELETE' });
      loadGlobalLogs();
      toast('日志已清空', 'success');
    });
    $('btn-download-log').addEventListener('click', () => {
      const txt = $('global-log-box').textContent;
      const blob = new Blob([txt], { type: 'text/plain;charset=utf-8' });
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = `frpc-${$('log-profile-select').value || 'log'}.log`;
      a.click();
      URL.revokeObjectURL(a.href);
    });

    // Options save
    $('btn-save-options').addEventListener('click', async () => {
      try {
        await api('/api/options', {
          method: 'PUT',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify({
            autoRestart: $('opt-autorestart').checked,
            restartDelayMs: parseInt($('opt-restart-delay').value, 10) || 5000,
            maxLogLines: parseInt($('opt-max-logs').value, 10) || 500,
          }),
        });
        toast('选项已保存', 'success');
      } catch (e) {
        toast(e.message, 'error');
      }
    });

    // Upload custom frpc binary
    $('btn-upload-frpc').addEventListener('click', () => $('frpc-upload-input').click());
    $('frpc-upload-input').addEventListener('change', async (e) => {
      const file = e.target.files[0];
      if (!file) return;
      e.target.value = '';
      const fd = new FormData();
      fd.append('file', file);
      toast('正在上传并验证 frpc 二进制...');
      try {
        const res = await api('/api/frpc/upload', { method: 'POST', body: fd });
        toast(`自定义 frpc (${res.version}) 已生效，重启隧道后使用新版本`, 'success');
        await loadInfo();
      } catch (err) {
        toast(err.message, 'error');
      }
    });

    $('btn-reset-frpc').addEventListener('click', async () => {
      if (!confirm('确定恢复使用套件内置的 frpc 版本吗？')) return;
      try {
        await api('/api/frpc/custom', { method: 'DELETE' });
        toast('已恢复内置 frpc', 'success');
        await loadInfo();
      } catch (err) {
        toast(err.message, 'error');
      }
    });
  }

  // Initial load & periodic status refresh
  bindEvents();
  loadInfo();
  loadProfiles(true);

  setInterval(() => {
    loadProfiles(false);
    if (state.activeTab === 'configs' && state.activeSubtab === 'inline-logs') {
      loadInlineLogs();
    } else if (state.activeTab === 'logs') {
      loadGlobalLogs();
    }
  }, 2500);
})();
