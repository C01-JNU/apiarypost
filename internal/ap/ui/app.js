const BASE = new URL('.', window.location.href).pathname.replace(/\/$/, '');

const state = {
  csrf: '',
  me: null,
  folder: 'inbox',
  messages: [],
  accounts: [],
  observe: '',
  replyTo: null,
  selected: null,
};

const $ = (id) => document.getElementById(id);

function show(el, yes = true) { el.hidden = !yes; }

function setError(id, msg) {
  const el = $(id);
  if (el) el.textContent = msg || '';
}

async function api(path, opts = {}) {
  const headers = new Headers(opts.headers || {});
  if (opts.body && !headers.has('Content-Type')) headers.set('Content-Type', 'application/json');
  if (opts.method && opts.method !== 'GET' && opts.method !== 'HEAD') {
    headers.set('X-CSRF-Token', state.csrf);
  }
  const res = await fetch(BASE + path, { credentials: 'same-origin', ...opts, headers });
  const ct = res.headers.get('content-type') || '';
  const data = ct.includes('application/json') ? await res.json() : await res.text();
  if (!res.ok) {
    const message = (data && (data.message || data.error)) || res.statusText;
    throw new Error(message);
  }
  return data;
}

function showLogin() {
  show($('login'), true);
  show($('app'), false);
}

function showApp() {
  show($('login'), false);
  show($('app'), true);
  $('me').textContent = `${state.me.display_name || ''} <${state.me.email}> (${state.me.role})`;
  show($('admin-btn'), state.me.role === 'admin');
  show($('observe-bar'), state.me.role === 'admin');
  if (state.me.role === 'admin') loadAccounts().catch(() => {});
}

async function boot() {
  try {
    const me = await api('/api/me');
    state.me = me.account;
    state.csrf = me.csrf || '';
    showApp();
    await loadMessages();
  } catch {
    showLogin();
  }
}

async function login() {
  setError('login-error', '');
  const email = $('login-email').value.trim();
  const password = $('login-password').value;
  try {
    const res = await fetch(BASE + '/api/login', {
      method: 'POST',
      credentials: 'same-origin',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ email, password }),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.message || data.error || 'login failed');
    state.me = data.account;
    state.csrf = data.csrf || '';
    showApp();
    await loadMessages();
  } catch (e) {
    setError('login-error', e.message);
  }
}

async function logout() {
  try { await api('/api/logout', { method: 'POST' }); } catch {}
  state.me = null;
  state.csrf = '';
  showLogin();
}

function folderLabel(f) {
  return f === 'sent' ? '已发送' : f === 'trash' ? '垃圾箱' : '收件箱';
}

async function loadMessages() {
  setError('list-meta', '');
  const params = new URLSearchParams({ folder: state.folder });
  if (state.observe) params.set('account', state.observe);
  const data = await api('/api/messages?' + params.toString());
  state.messages = data.messages || [];
  $('list-meta').textContent = `${folderLabel(state.folder)} · ${data.total || 0} 封` + (state.observe ? ` · 观察 ${state.observe}` : '');
  renderList();
}

function renderList() {
  const table = $('list');
  table.textContent = '';
  const head = document.createElement('tr');
  for (const t of ['', '发件人', '主题', '时间', '']) {
    const th = document.createElement('th');
    th.textContent = t;
    head.appendChild(th);
  }
  table.appendChild(head);
  for (const m of state.messages) {
    const tr = document.createElement('tr');
    if (!m.read) tr.className = 'unread';
    tr.tabIndex = 0;
    tr.title = '点击打开';
    const open = () => openMessage(m.id).catch((e) => alert(e.message));
    const mark = document.createElement('td');
    mark.textContent = m.read ? '' : '●';
    const from = document.createElement('td');
    from.textContent = m.from_name || m.from;
    const subj = document.createElement('td');
    subj.textContent = (m.has_attachments ? '📎 ' : '') + (m.subject || '(无主题)');
    const date = document.createElement('td');
    date.textContent = m.date.replace('T', ' ').replace('Z', '');
    const action = document.createElement('td');
    const btn = document.createElement('button');
    btn.textContent = '打开';
    btn.onclick = (e) => { e.stopPropagation(); open(); };
    action.appendChild(btn);
    tr.append(mark, from, subj, date, action);
    tr.onclick = open;
    tr.onkeydown = (e) => {
      if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); open(); }
    };
    table.appendChild(tr);
  }
}

async function markRead(id) {
  try { await api(`/api/messages/${id}/read`, { method: 'POST' }); } catch {}
}

async function openMessage(id) {
  const d = await api('/api/messages/' + encodeURIComponent(id));
  state.selected = d;
  if (!d.read && !state.observe) await markRead(id);
  renderDetail(d);
  if (window.matchMedia('(max-width: 800px)').matches) {
    document.getElementById('detail-pane').scrollIntoView({ behavior: 'smooth', block: 'start' });
  }
  loadThread(d.thread_id).catch(() => {});
}

function renderDetail(d) {
  show($('detail-empty'), false);
  show($('detail'), true);
  $('d-subject').textContent = d.subject || '(无主题)';
  $('d-meta').textContent = `From: ${d.from_name ? d.from_name + ' ' : ''}<${d.from}> · To: ${(d.to || []).join(', ')} · ${d.date}`;

  const actions = $('d-actions');
  actions.textContent = '';
  const observe = Boolean(state.observe);
  if (observe) {
    const note = document.createElement('span');
    note.className = 'muted';
    note.textContent = '管理员观察模式（只读）';
    actions.appendChild(note);
  }
  if (!observe) {
    const reply = document.createElement('button');
    reply.textContent = '回复';
    reply.onclick = () => openCompose(d);
    actions.appendChild(reply);

    const replyAll = document.createElement('button');
    replyAll.textContent = '全部回复';
    replyAll.onclick = () => openCompose(d, true);
    actions.appendChild(replyAll);

    if (d.folder === 'trash') {
      const restore = document.createElement('button');
      restore.textContent = '恢复';
      restore.onclick = () => restoreMessage(d.id);
      actions.appendChild(restore);
      const purge = document.createElement('button');
      purge.textContent = '彻底删除';
      purge.onclick = () => deleteMessage(d.id, true);
      actions.appendChild(purge);
    } else {
      const trash = document.createElement('button');
      trash.textContent = '移入垃圾箱';
      trash.onclick = () => deleteMessage(d.id, false);
      actions.appendChild(trash);
    }
  }

  $('d-text').textContent = d.text || '';
  const html = $('d-html');
  html.textContent = '';
  if (d.html) {
    const f = document.createElement('iframe');
    f.setAttribute('sandbox', '');
    f.className = 'mail-html';
    f.srcdoc = d.html;
    html.appendChild(f);
  }

  const att = $('d-attachments');
  att.textContent = '';
  for (const a of d.attachments || []) {
    const link = document.createElement('a');
    link.href = `${BASE}/api/messages/${encodeURIComponent(d.id)}/attachments/${a.index}`;
    link.textContent = `📎 ${a.filename || 'attachment'} (${a.size} B)`;
    link.setAttribute('download', a.filename || 'attachment');
    const div = document.createElement('div');
    div.appendChild(link);
    att.appendChild(div);
  }
}

async function loadThread(threadID) {
  const data = await api('/api/threads/' + encodeURIComponent(threadID));
  const box = $('d-thread');
  box.textContent = '';
  for (const m of data.messages || []) {
    const div = document.createElement('div');
    div.className = 'thread-item';
    const a = document.createElement('a');
    a.href = '#';
    a.textContent = `[${m.date.replace('T', ' ').replace('Z', '')}] ${m.from_name || m.from} — ${m.subject || '(无主题)'}`;
    a.onclick = (e) => { e.preventDefault(); openMessage(m.id).catch((err) => alert(err.message)); };
    div.appendChild(a);
    box.appendChild(div);
  }
}

async function deleteMessage(id, purge) {
  const q = purge ? '?purge=1' : '';
  await api(`/api/messages/${encodeURIComponent(id)}${q}`, { method: 'DELETE' });
  await loadMessages();
  show($('detail'), false);
  show($('detail-empty'), true);
}

async function restoreMessage(id) {
  await api(`/api/messages/${encodeURIComponent(id)}/restore`, { method: 'POST' });
  await loadMessages();
  show($('detail'), false);
  show($('detail-empty'), true);
}

function splitAddrs(v) {
  return v.split(',').map((s) => s.trim()).filter(Boolean);
}

function openCompose(d, all = false) {
  state.replyTo = d || null;
  $('c-title').textContent = d ? (all ? '全部回复' : '回复') : '写信';
  $('c-to').value = d ? d.from : '';
  $('c-cc').value = '';
  $('c-bcc').value = '';
  $('c-subject').value = d ? (d.subject && d.subject.toLowerCase().startsWith('re:') ? d.subject : 'Re: ' + (d.subject || '')) : '';
  $('c-text').value = '';
  $('c-files').value = '';
  setError('c-error', '');
  show($('compose'), true);
}

async function fileToAttachment(file) {
  const buf = new Uint8Array(await file.arrayBuffer());
  let bin = '';
  const chunk = 0x8000;
  for (let i = 0; i < buf.length; i += chunk) {
    bin += String.fromCharCode.apply(null, buf.subarray(i, i + chunk));
  }
  return {
    filename: file.name,
    content_type: file.type || 'application/octet-stream',
    content_base64: btoa(bin),
  };
}

async function sendCompose() {
  setError('c-error', '');
  const to = splitAddrs($('c-to').value);
  const cc = splitAddrs($('c-cc').value);
  const bcc = splitAddrs($('c-bcc').value);
  const subject = $('c-subject').value;
  const text = $('c-text').value;
  const files = Array.from($('c-files').files || []);
  try {
    const attachments = [];
    for (const f of files) attachments.push(await fileToAttachment(f));
    if (state.replyTo) {
      await api(`/api/messages/${encodeURIComponent(state.replyTo.id)}/reply`, {
        method: 'POST',
        body: JSON.stringify({ to, cc, bcc, subject, text, attachments }),
      });
    } else {
      await api('/api/send', {
        method: 'POST',
        body: JSON.stringify({ to, cc, bcc, subject, text, attachments }),
      });
    }
    show($('compose'), false);
    state.folder = 'sent';
    await loadMessages();
  } catch (e) {
    setError('c-error', e.message);
  }
}

async function loadAccounts() {
  const data = await api('/api/accounts');
  state.accounts = data.accounts || [];
  const select = $('observe');
  select.textContent = '';
  const own = document.createElement('option');
  own.value = '';
  own.textContent = `我的邮箱 (${state.me.email})`;
  select.appendChild(own);
  for (const a of state.accounts) {
    if (a.email === state.me.email) continue;
    const o = document.createElement('option');
    o.value = a.email;
    o.textContent = `${a.email} (${a.role})`;
    select.appendChild(o);
  }
  renderAccounts();
}

function renderAccounts() {
  const table = $('a-list');
  table.textContent = '';
  const head = document.createElement('tr');
  for (const t of ['邮箱', '角色', '状态', '']) {
    const th = document.createElement('th');
    th.textContent = t;
    head.appendChild(th);
  }
  table.appendChild(head);
  for (const a of state.accounts) {
    const tr = document.createElement('tr');
    const email = document.createElement('td');
    email.textContent = a.email;
    const role = document.createElement('td');
    role.textContent = a.role;
    const status = document.createElement('td');
    status.textContent = a.disabled ? 'disabled' : 'active';
    const actions = document.createElement('td');
    if (!a.disabled) {
      const tok = document.createElement('button');
      tok.textContent = '建 token';
      tok.onclick = () => createToken(a.id);
      actions.appendChild(tok);
      if (a.email !== state.me.email) {
        const del = document.createElement('button');
        del.textContent = '禁用';
        del.onclick = () => disableAccount(a.id);
        actions.appendChild(del);
      }
    }
    tr.append(email, role, status, actions);
    table.appendChild(tr);
  }
}

async function createAccount() {
  setError('a-result', '');
  const email = $('a-email').value.trim();
  const display_name = $('a-name').value.trim();
  const role = $('a-role').value;
  const password = $('a-password').value;
  try {
    const data = await api('/api/accounts', {
      method: 'POST',
      body: JSON.stringify({ email, display_name, role, password }),
    });
    let msg = `已创建 ${data.account.email}`;
    if (data.token) msg += `\ntoken（只显示一次）：${data.token}`;
    $('a-result').textContent = msg;
    await loadAccounts();
  } catch (e) {
    setError('a-result', e.message);
  }
}

async function createToken(id) {
  try {
    const data = await api(`/api/accounts/${id}/tokens`, {
      method: 'POST',
      body: JSON.stringify({ name: 'manual', scopes: 'read,send' }),
    });
    $('a-result').textContent = `token（只显示一次）：${data.token}`;
  } catch (e) {
    setError('a-result', e.message);
  }
}

async function disableAccount(id) {
  try {
    await api(`/api/accounts/${id}`, { method: 'DELETE' });
    await loadAccounts();
  } catch (e) {
    setError('a-result', e.message);
  }
}

async function loadAudit() {
  const data = await api('/api/audit');
  const table = $('audit');
  table.textContent = '';
  const head = document.createElement('tr');
  for (const t of ['时间', 'actor', '动作', '详情']) {
    const th = document.createElement('th');
    th.textContent = t;
    head.appendChild(th);
  }
  table.appendChild(head);
  for (const e of data.audit || []) {
    const tr = document.createElement('tr');
    for (const v of [e.ts, e.actor, e.action, e.detail]) {
      const td = document.createElement('td');
      td.textContent = v;
      tr.appendChild(td);
    }
    table.appendChild(tr);
  }
}

$('login-btn').onclick = () => login();
$('login-password').onkeydown = (e) => { if (e.key === 'Enter') login(); };
$('logout-btn').onclick = () => logout();
$('compose-btn').onclick = () => openCompose(null);
$('c-send').onclick = () => sendCompose();
$('c-cancel').onclick = () => show($('compose'), false);
$('admin-btn').onclick = () => { show($('admin'), true); loadAccounts().catch((e) => setError('a-result', e.message)); loadAudit().catch(() => {}); };
$('admin-close').onclick = () => show($('admin'), false);
$('a-create').onclick = () => createAccount();
$('observe-refresh').onclick = () => { state.observe = $('observe').value; loadMessages().catch((e) => alert(e.message)); };
$('observe').onchange = () => { state.observe = $('observe').value; loadMessages().catch((e) => alert(e.message)); };

for (const btn of document.querySelectorAll('[data-folder]')) {
  btn.onclick = () => {
    state.folder = btn.dataset.folder;
    show($('detail'), false);
    show($('detail-empty'), true);
    loadMessages().catch((e) => alert(e.message));
  };
}

boot();
