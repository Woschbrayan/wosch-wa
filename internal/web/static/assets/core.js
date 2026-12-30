// Base do painel: API, roteador, eventos em tempo real e componentes de interface.

export const state = { user: null, ws: null, wsOn: false, listeners: new Set() };

export const esc = (v) => String(v ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

export class ApiError extends Error {
  constructor(status, code, message, body) { super(message); this.status = status; this.code = code; this.body = body; }
}

export async function api(method, path, body, { raw = false } = {}) {
  const opts = { method, headers: {}, credentials: 'same-origin' };
  if (body !== undefined) { opts.headers['Content-Type'] = 'application/json'; opts.body = JSON.stringify(body); }
  const res = await fetch('/api/v1' + path, opts);
  if (raw) return res;
  const text = await res.text();
  let data = null;
  try { data = text ? JSON.parse(text) : null; } catch { data = text; }
  if (res.status === 401 && !path.startsWith('/auth/login')) { state.user = null; location.hash = '#/login'; }
  if (!res.ok) {
    const e = data?.error || {};
    throw new ApiError(res.status, e.code || 'error', e.message || data?.error || `HTTP ${res.status}`, data);
  }
  return data;
}

// ---------- ícones (traço, mesmo estilo do layout) ----------
const P = {
  grid: '<rect x="3" y="3" width="7" height="9" rx="1"/><rect x="14" y="3" width="7" height="5" rx="1"/><rect x="14" y="12" width="7" height="9" rx="1"/><rect x="3" y="16" width="7" height="5" rx="1"/>',
  phone: '<rect x="6" y="2" width="12" height="20" rx="2.5"/><path d="M11 18h2"/>',
  key: '<circle cx="8" cy="15" r="4"/><path d="m10.8 12.2 8.7-8.7M17 6l3 3M15 8l2 2"/>',
  users: '<circle cx="9" cy="8" r="4"/><path d="M2 21c0-4 3-6 7-6s7 2 7 6M16 4a4 4 0 0 1 0 8M22 21c0-3-1.5-5-4-5.7"/>',
  logs: '<path d="M13 5h8M13 12h8M13 19h8M3 6l2 2 3-3M3 13h5v5H3z"/>',
  book: '<path d="M4 19.5A2.5 2.5 0 0 1 6.5 17H20V3H6.5A2.5 2.5 0 0 0 4 5.5z"/><path d="M4 19.5A2.5 2.5 0 0 0 6.5 22H20v-5"/>',
  collapse: '<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M9 3v18M16 15l-3-3 3-3"/>',
  chev: '<path d="m6 9 6 6 6-6"/>',
  right: '<path d="m9 6 6 6-6 6"/>',
  arrow: '<path d="M5 12h14M13 6l6 6-6 6"/>',
  check: '<path d="m5 12 5 5 9-10"/>',
  x: '<path d="M6 6l12 12M18 6 6 18"/>',
  copy: '<rect x="9" y="9" width="12" height="12" rx="2"/><path d="M5 15V5a2 2 0 0 1 2-2h10"/>',
  edit: '<path d="M12 20h9M16.5 3.5a2.1 2.1 0 0 1 3 3L7 19l-4 1 1-4z"/>',
  trash: '<path d="M3 6h18M8 6V4h8v2M6 6l1 14h10l1-14"/>',
  refresh: '<path d="M21 12a9 9 0 1 1-3-6.7L21 8M21 3v5h-5"/>',
  power: '<path d="M12 2v10M18.4 6.6a9 9 0 1 1-12.8 0"/>',
  logout: '<path d="M9 21H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h4M16 17l5-5-5-5M21 12H9"/>',
  download: '<path d="M21 15v4a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2v-4M7 10l5 5 5-5M12 15V3"/>',
  qr: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><path d="M14 14h3v3h-3zM20 14v.01M14 20h.01M17 20h4v-3"/>',
  hash: '<path d="M4 9h16M4 15h16M10 3 8 21M16 3l-2 18"/>',
  menu: '<path d="M3 6h18M3 12h18M3 18h18"/>',
  play: '<path d="m6 4 14 8-14 8z"/>',
  eye: '<path d="M2 12s3.5-7 10-7 10 7 10 7-3.5 7-10 7S2 12 2 12z"/><circle cx="12" cy="12" r="3"/>',
  mail: '<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m22 7-10 6L2 7"/>',
  lock: '<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>',
  send: '<path d="m22 2-7 20-4-9-9-4z"/><path d="M22 2 11 13"/>',
  gear: '<circle cx="12" cy="12" r="3"/><path d="M19.4 15a1.7 1.7 0 0 0 .3 1.8l.1.1a2 2 0 1 1-2.8 2.8l-.1-.1a1.7 1.7 0 0 0-1.8-.3 1.7 1.7 0 0 0-1 1.5V21a2 2 0 0 1-4 0v-.1a1.7 1.7 0 0 0-1.1-1.5 1.7 1.7 0 0 0-1.8.3l-.1.1a2 2 0 1 1-2.8-2.8l.1-.1a1.7 1.7 0 0 0 .3-1.8 1.7 1.7 0 0 0-1.5-1H3a2 2 0 0 1 0-4h.1a1.7 1.7 0 0 0 1.5-1.1 1.7 1.7 0 0 0-.3-1.8l-.1-.1a2 2 0 1 1 2.8-2.8l.1.1a1.7 1.7 0 0 0 1.8.3H9a1.7 1.7 0 0 0 1-1.5V3a2 2 0 0 1 4 0v.1a1.7 1.7 0 0 0 1 1.5 1.7 1.7 0 0 0 1.8-.3l.1-.1a2 2 0 1 1 2.8 2.8l-.1.1a1.7 1.7 0 0 0-.3 1.8V9a1.7 1.7 0 0 0 1.5 1H21a2 2 0 0 1 0 4h-.1a1.7 1.7 0 0 0-1.5 1z"/>',
  pin: '<path d="M12 17v5M9 3h6l-1 6 4 3v2H6v-2l4-3z"/>',
  archive: '<rect x="2" y="4" width="20" height="5" rx="1"/><path d="M4 9v10a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V9M10 13h4"/>',
  bellOff: '<path d="M13.7 21a2 2 0 0 1-3.4 0M18.6 13A17.9 17.9 0 0 1 18 8M6.3 6.3A6 6 0 0 0 6 8c0 7-3 9-3 9h14M18 8a6 6 0 0 0-9.3-5M2 2l20 20"/>',
  list: '<path d="M8 6h13M8 12h13M8 18h13M3 6h.01M3 12h.01M3 18h.01"/>',
  cards: '<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>',
};
export const icon = (name, size = 16, sw = 1.6) =>
  `<svg width="${size}" height="${size}" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="${sw}" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">${P[name] || ''}</svg>`;

// ---------- formatação ----------
export function fmtDate(v, withTime = true) {
  if (!v) return '—';
  const d = new Date(v);
  return d.toLocaleString('pt-BR', withTime ? { day: '2-digit', month: 'short', hour: '2-digit', minute: '2-digit' } : { day: '2-digit', month: 'short', year: 'numeric' });
}
export function fmtAgo(v) {
  if (!v) return 'nunca';
  const s = (Date.now() - new Date(v).getTime()) / 1000;
  if (s < 60) return 'agora';
  if (s < 3600) return `há ${Math.floor(s / 60)} min`;
  if (s < 86400) return `há ${Math.floor(s / 3600)} h`;
  if (s < 86400 * 30) return `há ${Math.floor(s / 86400)} d`;
  return fmtDate(v, false);
}
export const fmtNum = (n) => (n ?? 0).toLocaleString('pt-BR');
export function fmtPhone(p) {
  if (!p) return '';
  const d = String(p).replace(/\D/g, '');
  if (d.startsWith('55') && (d.length === 12 || d.length === 13)) {
    const ddd = d.slice(2, 4), num = d.slice(4);
    return `+55 ${ddd} ${num.length === 9 ? num.slice(0, 5) + '-' + num.slice(5) : num.slice(0, 4) + '-' + num.slice(4)}`;
  }
  return '+' + d;
}
export const initials = (s) => (s || '?').trim().split(/\s+/).slice(0, 2).map((w) => w[0]).join('').toUpperCase();

const STATUS = {
  connected: ['ok', 'Conectado'], pairing: ['info', 'Aguardando leitura'], connecting: ['warn', 'Conectando'],
  reconnecting: ['warn', 'Reconectando'], disconnected: ['off', 'Desligado'], logged_out: ['err', 'Deslogado'],
  banned: ['err', 'Banido'], failed: ['err', 'Falha'], replaced: ['err', 'Substituído'], deleting: ['off', 'Excluindo'],
};
export function statusBadge(st) {
  const [k, label] = STATUS[st] || ['off', st || '—'];
  return `<span class="badge b-${k}"><i></i>${esc(label)}</span>`;
}
export const badge = (kind, label) => `<span class="badge b-${kind}"><i></i>${esc(label)}</span>`;
export function httpBadge(code) {
  const k = code >= 500 ? 'err' : code >= 400 ? 'warn' : code >= 300 ? 'info' : 'ok';
  return badge(k, code ?? 'erro');
}

// JSON com cores
export function jsonHTML(v) {
  const s = typeof v === 'string' ? v : JSON.stringify(v, null, 2);
  if (typeof v === 'string' && !/^[[{]/.test(v.trim())) return esc(s);
  return esc(s).replace(/(&quot;(\\u[a-zA-Z0-9]{4}|\\[^u]|[^\\&])*?&quot;)(\s*:)?|\b(true|false|null)\b|-?\d+(?:\.\d*)?(?:[eE][+-]?\d+)?/g, (m, str, _2, colon, lit) => {
    if (str) return colon ? `<span class="k">${str}</span>${colon}` : `<span class="s">${str}</span>`;
    if (lit) return `<span class="b">${m}</span>`;
    return `<span class="n">${m}</span>`;
  });
}

// ---------- toast / modal / menu ----------
export function toast(msg, type = 'ok') {
  const el = document.createElement('div');
  el.className = 'toast' + (type === 'err' ? ' err' : '');
  el.innerHTML = `<span class="ti">${icon(type === 'err' ? 'x' : 'check', 13, 2.4)}</span><span>${esc(msg)}</span>`;
  document.getElementById('toasts').appendChild(el);
  setTimeout(() => el.remove(), type === 'err' ? 6000 : 3500);
}
export const toastErr = (e) => toast(e?.message || String(e), 'err');

export function modal({ title, eyebrow = '', body, foot = '', wide = false, onClose }) {
  const ov = document.createElement('div');
  ov.className = 'overlay';
  ov.innerHTML = `<div class="modal ${wide ? 'wide' : ''}" role="dialog" aria-modal="true" aria-label="${esc(title)}">
    <div class="modal-head"><div>${eyebrow ? `<span class="eyebrow">${esc(eyebrow)}</span>` : ''}<h3>${esc(title)}</h3></div>
    <button class="icon-btn" data-close aria-label="Fechar">${icon('x', 14)}</button></div>
    <div class="modal-body">${body}</div>${foot ? `<div class="modal-foot">${foot}</div>` : ''}</div>`;
  const close = () => { ov.remove(); document.removeEventListener('keydown', onKey); onClose?.(); };
  const onKey = (e) => { if (e.key === 'Escape') close(); };
  ov.addEventListener('click', (e) => { if (e.target === ov || e.target.closest('[data-close]')) close(); });
  document.addEventListener('keydown', onKey);
  document.body.appendChild(ov);
  ov.querySelector('input,select,textarea')?.focus();
  return { el: ov, close };
}

export function confirmDialog({ title, text, confirm = 'Confirmar', danger = false }) {
  return new Promise((resolve) => {
    let done = false;
    const m = modal({
      title, body: `<p style="font-size:12px;color:var(--texto-2);line-height:1.7;margin:0">${text}</p>`,
      foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn ${danger ? 'danger' : ''}" data-ok>${esc(confirm)}</button>`,
      onClose: () => { if (!done) resolve(false); },
    });
    m.el.querySelector('[data-ok]').onclick = () => { done = true; m.close(); resolve(true); };
  });
}

export function actionMenu(anchor, items) {
  document.querySelectorAll('.menu').forEach((m) => m.remove());
  const menu = document.createElement('div');
  menu.className = 'menu';
  menu.innerHTML = items.map((it, i) => it === '-' ? '<hr>' :
    `<button data-i="${i}" class="${it.danger ? 'danger' : ''}">${icon(it.icon || 'right', 14, 1.8)}${esc(it.label)}</button>`).join('');
  document.body.appendChild(menu);
  const r = anchor.getBoundingClientRect();
  menu.style.top = `${r.bottom + window.scrollY + 6}px`;
  menu.style.left = `${Math.max(8, Math.min(r.right + window.scrollX - menu.offsetWidth, window.innerWidth - menu.offsetWidth - 8))}px`;
  const off = (e) => { if (!menu.contains(e.target)) { menu.remove(); document.removeEventListener('mousedown', off); } };
  setTimeout(() => document.addEventListener('mousedown', off));
  menu.addEventListener('click', (e) => {
    const b = e.target.closest('button[data-i]');
    if (!b) return;
    menu.remove();
    items[+b.dataset.i].onClick?.();
  });
}

export async function copy(text) {
  try { await navigator.clipboard.writeText(text); toast('Copiado'); } catch { toast('Não foi possível copiar', 'err'); }
}

export function switchHTML(id, on, label) {
  return `<button type="button" class="switch" role="switch" id="${id}" aria-checked="${on ? 'true' : 'false'}" aria-label="${esc(label)}"><span></span></button>`;
}
export function bindSwitches(root) {
  root.querySelectorAll('.switch').forEach((s) => { s.onclick = () => s.setAttribute('aria-checked', s.getAttribute('aria-checked') === 'true' ? 'false' : 'true'); });
}
export const isOn = (root, id) => root.querySelector('#' + id)?.getAttribute('aria-checked') === 'true';

// ---------- tempo real ----------
export function connectWS() {
  if (state.ws) return;
  const proto = location.protocol === 'https:' ? 'wss' : 'ws';
  const ws = new WebSocket(`${proto}://${location.host}/api/v1/ws`);
  state.ws = ws;
  ws.onopen = () => setLive(true);
  ws.onmessage = (e) => {
    let ev; try { ev = JSON.parse(e.data); } catch { return; }
    state.listeners.forEach((fn) => { try { fn(ev); } catch (err) { console.error(err); } });
  };
  ws.onclose = () => { state.ws = null; setLive(false); if (state.user) setTimeout(connectWS, 3000); };
}
function setLive(on) {
  state.wsOn = on;
  document.querySelectorAll('.live').forEach((el) => { el.classList.toggle('on', on); el.querySelector('span').textContent = on ? 'Tempo real' : 'Offline'; });
}
export function onEvent(fn) { state.listeners.add(fn); return () => state.listeners.delete(fn); }

// ---------- paginação "carregar mais" ----------
export function pager(container, fetchPage, renderRows) {
  let cursor = null, loading = false;
  const more = async (reset) => {
    if (loading) return;
    loading = true;
    try {
      if (reset) cursor = null;
      const res = await fetchPage(cursor);
      renderRows(res.data || [], reset);
      cursor = res.next_cursor;
      const btn = container.querySelector('[data-more]');
      if (btn) btn.hidden = !cursor;
    } catch (e) { toastErr(e); } finally { loading = false; }
  };
  container.querySelector('[data-more]')?.addEventListener('click', () => more(false));
  return { reload: () => more(true) };
}

// foto de perfil com fallback para iniciais (a foto carrega sob demanda e fica em cache no servidor)
export function avatarHTML(url, name, size = 36, group = false) {
  const ini = esc(initials(name));
  const img = url ? `<img data-src="${esc(url)}" alt="">` : '';
  return `<span class="pic ${group ? 'g' : ''}" style="width:${size}px;height:${size}px"><span class="ini" style="font-size:${Math.max(9, size / 3.2)}px">${ini}</span>${img}</span>`;
}

// ícones de estado da conversa (fixada, arquivada, silenciada)
export function chatStateIcons(c) {
  const out = [];
  if (c.pinned) out.push(`<span title="Fixada">${icon('pin', 12, 1.8)}</span>`);
  if (c.muted) out.push(`<span title="Silenciada${c.muted_until && !c.muted_until.startsWith('9999') ? ' até ' + fmtDate(c.muted_until) : ''}">${icon('bellOff', 12, 1.8)}</span>`);
  if (c.archived) out.push(`<span title="Arquivada">${icon('archive', 12, 1.8)}</span>`);
  return out.length ? `<span class="state-ic">${out.join('')}</span>` : '';
}

// texto com menções destacadas (body_rendered já vem com @Nome)
export function messageText(m) {
  const txt = m.body_rendered ?? m.body;
  if (!txt) return '';
  let html = esc(txt).replace(/\n/g, '<br>');
  (m.mentions || []).forEach((p) => {
    const label = p.name || p.phone;
    if (label) html = html.split('@' + esc(label)).join(`<span class="mention" title="${esc(p.phone ? fmtPhone(p.phone) : p.jid)}">@${esc(label)}</span>`);
  });
  return html;
}

// Fila de fotos: no máximo 3 ao mesmo tempo, para não ocupar as conexões do navegador
// que a API precisa. Se a foto ainda está sendo buscada no WhatsApp, tenta de novo.
const avQueue = [];
let avActive = 0;
function pumpAvatars() {
  while (avActive < 3 && avQueue.length) {
    const img = avQueue.shift();
    if (!img.isConnected) continue;
    avActive++;
    const tries = +(img.dataset.try || 0);
    const finish = () => { avActive--; pumpAvatars(); };
    img.onload = () => { img.classList.add('ok'); finish(); };
    img.onerror = () => {
      finish();
      if (tries < 2) {
        img.dataset.try = tries + 1;
        setTimeout(() => { if (img.isConnected) { avQueue.push(img); pumpAvatars(); } }, 3500);
      } else img.remove();
    };
    const src = img.dataset.src;
    img.src = tries ? src + (src.includes('?') ? '&' : '?') + 'r=' + tries : src;
  }
}
new MutationObserver(() => {
  document.querySelectorAll('img[data-src]:not([data-q])').forEach((i) => { i.dataset.q = '1'; avQueue.push(i); });
  pumpAvatars();
}).observe(document.body, { childList: true, subtree: true });
