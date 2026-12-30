import { state, api, esc, icon, initials, connectWS, toastErr, onEvent, fmtNum, statusBadge, fmtAgo } from './core.js';
import { instancesPage, instanceDetailPage } from './instances.js';
import { keysPage, usersPage, logsPage } from './admin.js';
import { docsPage } from './docs.js';

const root = document.getElementById('root');
let cleanup = [];

const NAV = [
  { href: '#/', key: '', label: 'Visão geral', icon: 'grid' },
  { href: '#/docs', key: 'docs', label: 'Documentação', icon: 'book' },
  { href: '#/instancias', key: 'instancias', label: 'Instâncias', icon: 'phone', count: true },
  { href: '#/logs', key: 'logs', label: 'Logs', icon: 'logs' },
];

const ADMIN_NAV = [
  { href: '#/usuarios', key: 'usuarios', label: 'Usuários', icon: 'users', admin: true },
  { href: '#/chaves', key: 'chaves', label: 'Chaves de API', icon: 'key' },
];

const navLink = (n, section) => `<a href="${n.href}" class="${n.key === section ? 'active' : ''}">
  <span class="ic">${icon(n.icon, 18)}</span><span class="txt">${n.label}</span>${n.count ? '<span class="count" id="nav-count" hidden></span>' : ''}</a>`;

function layout(section, crumb) {
  const u = state.user;
  const collapsed = localStorageGet('wosch-collapsed') === '1';
  return `<div class="app ${collapsed ? 'collapsed' : ''}" id="app">
    <aside class="sidebar">
      <a class="brand" href="#/"><img src="/assets/logo.png" alt=""><span><b>Wosch</b><i>WA</i></span></a>
      <button class="collapse-btn" id="collapse" aria-label="Recolher menu">${icon('collapse', 14, 1.8)}</button>
      <span class="nav-label">PRINCIPAL</span>
      <nav class="nav" aria-label="Principal">
        ${NAV.map((n) => navLink(n, section)).join('')}
      </nav>
      <div class="nav-admin ${ADMIN_NAV.some((n) => n.key === section) ? 'open' : ''}" id="nav-admin">
        <nav class="nav" aria-label="Administração">
          <button type="button" class="nav-toggle" id="nav-admin-btn" aria-expanded="${ADMIN_NAV.some((n) => n.key === section)}">
            <span class="ic">${icon('gear', 18)}</span><span class="txt">Administração</span><span class="chev">${icon('chev', 14, 2)}</span></button>
          <div class="nav-sub">${ADMIN_NAV.filter((n) => !n.admin || u.role === 'admin').map((n) => navLink(n, section)).join('')}</div>
        </nav>
      </div>
    </aside>
    <div class="main">
      <header class="header">
        <div style="display:flex;align-items:center;gap:12px">
          <button class="icon-btn mobile-menu" id="mobile-menu" aria-label="Abrir menu">${icon('menu', 15)}</button>
          <span class="crumbs">Wosch WA<span class="sep">/</span><b>${esc(crumb)}</b></span>
        </div>
        <div class="header-right">
          <span class="live ${state.wsOn ? 'on' : ''}"><i></i><span>${state.wsOn ? 'Tempo real' : 'Offline'}</span></span>
          <button class="user-btn" id="user-btn" aria-label="Menu do usuário"><span class="avatar">${esc(initials(u.name))}</span>
            <span class="who">${esc(u.name)}<small>${esc(u.email || '')} · ${esc(u.role)}</small></span>${icon('chev', 13, 2)}</button>
        </div>
      </header>
      <main class="content" id="page"></main>
    </div>
  </div>`;
}

function localStorageGet(k) { try { return localStorage.getItem(k); } catch { return null; } }
function localStorageSet(k, v) { try { localStorage.setItem(k, v); } catch { /* sem storage */ } }

function bindLayout() {
  document.getElementById('nav-admin-btn').onclick = (e) => {
    const box = document.getElementById('nav-admin');
    box.classList.toggle('open');
    e.currentTarget.setAttribute('aria-expanded', box.classList.contains('open'));
  };
  document.getElementById('collapse').onclick = () => {
    const app = document.getElementById('app');
    app.classList.toggle('collapsed');
    localStorageSet('wosch-collapsed', app.classList.contains('collapsed') ? '1' : '0');
  };
  document.getElementById('mobile-menu').onclick = () => document.getElementById('app').classList.toggle('menu-open');
  document.getElementById('user-btn').onclick = async (e) => {
    const { actionMenu } = await import('./core.js');
    actionMenu(e.currentTarget, [
      { label: 'Chaves de API', icon: 'key', onClick: () => (location.hash = '#/chaves') },
      { label: 'Documentação', icon: 'book', onClick: () => (location.hash = '#/docs') },
      '-',
      { label: 'Sair', icon: 'logout', danger: true, onClick: async () => { await api('POST', '/auth/logout').catch(() => {}); state.user = null; state.ws?.close(); location.hash = '#/login'; } },
    ]);
  };
  api('GET', '/instances').then((r) => {
    const n = (r.data || []).filter((i) => i.status === 'connected').length;
    const el = document.getElementById('nav-count');
    if (el && r.data?.length) { el.hidden = false; el.textContent = `${n}/${r.data.length}`; }
  }).catch(() => {});
}

// ---------- login ----------
function loginPage() {
  root.innerHTML = `<div class="login">
    <div class="login-art">
      <a class="brand" href="#/" style="margin:0;align-self:flex-start"><img src="/assets/logo.png" alt="" style="width:46px;height:46px"><span><b>Wosch</b><i>WA</i></span></a>
      <div style="margin-top:62px;position:relative;z-index:1">
        <span class="kicker">SUA API. SEUS NÚMEROS. SEUS DADOS.</span>
        <h1>Todos os seus<br>WhatsApps num só lugar.</h1>
        <p>Conecte por QR code ou código, sincronize 180 dias<br>de conversas e envie tudo por API.</p>
      </div>
      <div class="orbit">
        <span class="ring" style="width:320px;height:320px;border:1px solid #D7E4FA"></span>
        <span class="ring" style="width:435px;height:435px;border:1px solid #E2EBFA"></span>
        <span class="obj o-chart" style="position:absolute;left:calc(50% + 40px);top:calc(50% - 70px);width:190px;height:190px;transform:rotate(6deg);z-index:2"></span>
        <div class="float" style="left:calc(50% - 170px);top:calc(50% + 100px);transform:rotate(-3deg)"><span style="display:grid;place-items:center;width:23px;height:23px;border-radius:8px;background:#EDF6F2;color:#53A783">${icon('check', 13, 2.4)}</span>Número conectado.</div>
      </div>
      <div style="display:flex;align-items:center;gap:4px;font-size:8px;color:#93A5C0;margin-top:20px"><span class="dot"></span>Tecnologia feita com clareza.<span style="margin-left:auto">Wosch Software</span></div>
    </div>
    <div class="login-form">
      <span style="position:absolute;right:30px;top:28px;font-size:8px;letter-spacing:1.6px;color:#8E99AA"><span class="dot" style="width:4px;height:4px"></span>WOSCH WA</span>
      <div class="box">
        <span style="display:flex;align-items:center;justify-content:center;width:48px;height:48px;background:var(--cor-suave);color:var(--cor);border-radius:15px;margin-bottom:31px">${icon('grid', 20)}</span>
        <span class="eyebrow" style="font-size:8px;letter-spacing:1.6px">BEM-VINDO AO SEU PAINEL</span>
        <h2>Bom ter você<br>por aqui.</h2>
        <p style="font-size:11px;color:#99A3B3;line-height:1.8;margin:0 0 14px">Entre para gerenciar instâncias, chaves e logs.</p>
        <form id="login-form" style="display:flex;flex-direction:column">
          <label for="lg-email" class="lbl" style="margin:20px 0 9px">E-mail</label>
          <div class="login-input">${icon('mail', 15)}<input id="lg-email" type="email" autocomplete="username" placeholder="seu@email.com" required></div>
          <label for="lg-pass" class="lbl" style="margin:20px 0 9px">Senha</label>
          <div class="login-input">${icon('lock', 15)}<input id="lg-pass" type="password" autocomplete="current-password" placeholder="Digite sua senha" required></div>
          <div id="lg-err" class="alert err" style="margin-top:16px" hidden></div>
          <button class="btn" type="submit" style="margin-top:28px;min-height:49px;gap:20px">Entrar no painel${icon('arrow', 16, 1.8)}</button>
        </form>
      </div>
      <div style="display:flex;justify-content:space-between;gap:30px;font-size:8px;color:#AFB7C4;width:100%"><span style="color:#8D99AC">Wosch Software</span><span>API de WhatsApp multi-instância.</span></div>
    </div>
  </div>`;
  document.getElementById('login-form').onsubmit = async (e) => {
    e.preventDefault();
    const err = document.getElementById('lg-err');
    err.hidden = true;
    try {
      const r = await api('POST', '/auth/login', { email: document.getElementById('lg-email').value, password: document.getElementById('lg-pass').value });
      state.user = r.user;
      connectWS();
      location.hash = '#/';
    } catch (ex) { err.textContent = ex.message; err.hidden = false; }
  };
}

// ---------- visão geral ----------
async function dashboardPage(page) {
  const first = (state.user.name || '').split(' ')[0];
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Seus números, com mais clareza</span>
    <h1>Olá, ${esc(first)}.<span style="font-size:11px;color:var(--cor);margin-left:12px;vertical-align:middle">●</span></h1>
    <p>Tudo o que está acontecendo nas suas instâncias agora.</p></div>
    <a class="btn" href="#/instancias?nova=1"><span class="plus">+</span>Nova instância</a></div>
    <div id="kpis" class="kpis"><div class="kpi"><div class="spinner"></div></div></div>
    <div class="row" style="margin-top:23px">
      <section class="card" style="flex:1.65 1 420px"><div class="card-head"><div><h2>Envios nos últimos 7 dias</h2><p class="sub">Mensagens enviadas pela API (todas as instâncias)</p></div></div><div id="chart"></div></section>
      <section class="hero" style="flex:1 1 300px"><span class="eyebrow">DO QR CODE AO PRIMEIRO ENVIO</span>
        <h2>Conecte um número.<br>Comece a enviar.</h2><p>Crie uma instância, leia o QR code<br>e gere uma chave de API.</p>
        <a class="btn sec sm" href="#/docs" style="position:relative;z-index:1">Ver a documentação <span style="color:var(--cor);margin-left:6px">↗</span></a>
        <span class="obj o-folder"></span></section>
    </div>
    <div class="section-title"><div><h2>Instâncias<span class="pill-count" id="inst-count">0</span></h2><p>Status ao vivo de cada número conectado.</p></div><a href="#/instancias" class="small">Ver todas ↗</a></div>
    <div id="inst-mini" class="inst-grid"></div>
    <div class="row" style="margin-top:23px">
      <section class="card" style="flex:1.5 1 380px"><div class="card-head"><h2>Eventos recentes</h2><a href="#/logs/eventos" class="small">Ver tudo →</a></div><div id="events"></div></section>
      <section class="card" style="flex:1 1 280px"><h2>Saúde da plataforma</h2><div id="health"></div></section>
    </div>
    <footer class="footer"><span>Wosch Software</span><span>API própria de WhatsApp multi-instância.</span><span>v1.0</span></footer>`;
  try {
    const [st, inst, ev] = await Promise.all([api('GET', '/stats'), api('GET', '/instances'), api('GET', '/logs/events?limit=6').catch(() => ({ data: [] }))]);
    const conn = st.instances.by_status.connected || 0;
    const series = st.sends_last_7_days || [];
    const spark = (vals) => { const mx = Math.max(1, ...vals); return `<span class="spark">${vals.map((v) => `<i style="height:${Math.max(12, (v / mx) * 100)}%"></i>`).join('')}</span>`; };
    const sends = series.map((s) => s.sent);
    document.getElementById('kpis').innerHTML = [
      ['Instâncias conectadas', `${conn}<small style="font-size:16px;color:var(--muted-2)">/${st.instances.total}</small>`, 'o-folder', 'Gerenciar instâncias', '#/instancias'],
      ['Envios hoje', fmtNum(st.sends_today.sent), 'o-chart', `${fmtNum(st.sends_today.failed)} falhas · ${fmtNum(st.sends_today.queued)} na fila`, '#/logs/api'],
      ['Mensagens hoje', fmtNum(st.messages_today), 'o-people', 'Recebidas e enviadas', '#/instancias'],
      ['Requisições 24h', fmtNum(st.api_24h.requests), 'o-check', `${fmtNum(st.api_24h.errors)} erros · p95 ${st.api_24h.p95_latency_ms ? Math.round(st.api_24h.p95_latency_ms) + 'ms' : '—'}`, '#/logs/api'],
    ].map(([t, v, o, sub, href]) => `<a class="kpi" href="${href}" style="color:inherit"><div class="kpi-top"><span>${t}</span><span class="obj ${o}" style="width:34px;height:34px"></span></div>
      <div class="kpi-mid"><strong>${v}</strong>${spark(sends.length ? sends : [1, 2, 1, 3, 2, 4])}</div><div class="kpi-bot"><span>${sub}</span><span style="color:#A7B5C9">↗</span></div></a>`).join('');

    const mx = Math.max(4, ...sends);
    const step = Math.ceil(mx / 3);
    const days = ['Dom', 'Seg', 'Ter', 'Qua', 'Qui', 'Sex', 'Sáb'];
    document.getElementById('chart').innerHTML = `<div style="display:flex;align-items:center;gap:10px;margin-top:4px"><strong style="font-size:27px;letter-spacing:-1px;font-weight:400">${fmtNum(sends.at(-1) || 0)}</strong>
      <span style="font-size:9px;color:#9AA5B5">envios<b style="display:block;font-weight:400;font-size:8px;margin-top:3px;color:#AAB2C0">hoje</b></span>
      <span style="margin-left:auto;font-size:9px;color:#939AA6"><i class="dot"></i>Enviadas</span></div>
      <div class="bars"><div class="axis"><span>${step * 3}</span><span>${step * 2}</span><span>${step}</span><span>0</span></div>
      <div class="cols">${series.map((s, i) => `<div class="col ${i === series.length - 1 ? 'last' : ''}" title="${s.sent} envios"><span style="height:${(s.sent / (step * 3)) * 100}%"></span>
      <small>${days[new Date(s.date + 'T12:00:00').getDay()]}</small></div>`).join('')}</div></div>`;

    const list = inst.data || [];
    document.getElementById('inst-count').textContent = list.length;
    document.getElementById('inst-mini').innerHTML = list.length ? list.slice(0, 6).map((i) => `<a class="inst-card" href="#/instancias/${i.id}" style="color:inherit">
      <div class="top"><span>#${i.id} · ${esc(i.platform || 'WhatsApp')}</span>${statusBadge(i.status)}</div>
      <h3>${esc(i.name)}</h3><p class="phone">${esc(i.phone ? '+' + i.phone : 'Sem número pareado')}</p>
      <div class="foot"><span class="muted">${fmtNum(i.chats)} conversas · ${fmtNum(i.contacts)} contatos</span><span class="muted">${fmtAgo(i.last_seen_at)}</span></div></a>`).join('')
      : `<div class="card empty" style="grid-column:1/-1"><span class="obj o-folder"></span><h3>Nenhuma instância ainda</h3><p>Crie a primeira e conecte um número por QR code ou código.</p><a class="btn" href="#/instancias?nova=1"><span class="plus">+</span>Nova instância</a></div>`;

    const lvl = { info: 'info', warn: 'warn', error: 'err' };
    document.getElementById('events').innerHTML = (ev.data || []).length ? ev.data.map((e) => `<div style="display:flex;gap:12px;align-items:flex-start;padding:13px 0;border-bottom:1px solid var(--linha)">
      <span class="badge b-${lvl[e.level] || 'off'}" style="flex-shrink:0"><i></i>${esc(e.type)}</span>
      <span style="flex:1;min-width:0"><span style="font-size:11px;display:block">${esc(e.message)}</span><small class="muted" style="font-size:9px">${esc(e.instance_name || 'Sistema')} · ${fmtAgo(e.created_at)}</small></span></div>`).join('')
      : '<p class="muted small">Nenhum evento ainda. Eles aparecem quando uma instância conecta, sincroniza ou envia.</p>';

    const coverage = st.contacts.total ? Math.round((st.contacts.with_phone / st.contacts.total) * 100) : 0;
    document.getElementById('health').innerHTML = `
      <div style="display:flex;gap:12px;margin-top:22px"><span style="width:6px;height:6px;background:var(--cor);border:3px solid var(--cor-suave);box-sizing:content-box;border-radius:50%;margin-top:2px"></span>
        <span><span style="font-size:10px;display:block">Números reais dos contatos com interação</span><small class="muted" style="font-size:9px;line-height:2">${fmtNum(st.contacts.with_phone)} de ${fmtNum(st.contacts.total)} (${coverage}%) · agenda, grupos e conversas</small></span></div>
      <div class="progress" style="margin:6px 0 0 18px"><span style="width:${coverage}%"></span></div>
      <div style="display:flex;gap:12px;margin-top:22px"><span style="width:6px;height:6px;background:${st.dropped_logs ? '#D8A652' : '#48AD82'};border:3px solid ${st.dropped_logs ? '#FFF9EF' : '#EFF8F3'};box-sizing:content-box;border-radius:50%;margin-top:2px"></span>
        <span><span style="font-size:10px;display:block">Gravação de logs</span><small class="muted" style="font-size:9px;line-height:2">${st.dropped_logs ? fmtNum(st.dropped_logs) + ' logs descartados por excesso' : 'Sem perdas'}</small></span></div>
      <div style="font-size:8px;color:#A6AFBF;background:#F8FAFC;border-radius:5px;margin-top:20px;padding:9px">Atualiza em tempo real pelo WebSocket</div>`;
  } catch (e) { toastErr(e); }
  cleanup.push(onEvent((ev) => { if (ev.event === 'connection') dashboardPage(page); }));
}

// ---------- roteador ----------
async function route() {
  cleanup.forEach((fn) => fn());
  cleanup = [];
  document.querySelectorAll('.overlay,.menu').forEach((el) => el.remove());
  const hash = location.hash.replace(/^#\/?/, '');
  const [pathPart, query = ''] = hash.split('?');
  const parts = pathPart.split('/').filter(Boolean);
  const params = new URLSearchParams(query);

  if (!state.user) {
    try { state.user = await api('GET', '/auth/me'); connectWS(); } catch { state.user = null; }
  }
  if (parts[0] === 'login' || !state.user) { if (state.user) { location.hash = '#/'; return; } loginPage(); return; }

  const section = parts[0] || '';
  const crumbs = { '': 'Visão geral', instancias: 'Instâncias', chaves: 'Chaves de API', logs: 'Logs', usuarios: 'Usuários', docs: 'Documentação' };
  root.innerHTML = layout(section, crumbs[section] || 'Visão geral');
  bindLayout();
  const page = document.getElementById('page');
  const ctx = { page, params, parts, onCleanup: (fn) => cleanup.push(fn) };
  try {
    if (section === 'instancias' && parts[1]) await instanceDetailPage(ctx, +parts[1], parts[2] || 'geral');
    else if (section === 'instancias') await instancesPage(ctx);
    else if (section === 'chaves') await keysPage(ctx);
    else if (section === 'usuarios') await usersPage(ctx);
    else if (section === 'logs') await logsPage(ctx, parts[1] || 'api');
    else if (section === 'docs') await docsPage(ctx);
    else await dashboardPage(page);
  } catch (e) { toastErr(e); }
  window.scrollTo(0, 0);
}

window.addEventListener('hashchange', route);
route();
