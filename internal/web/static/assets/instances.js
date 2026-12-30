import {
  api, esc, icon, modal, toast, toastErr, confirmDialog, actionMenu, statusBadge, fmtNum, fmtAgo, fmtDate, fmtPhone,
  switchHTML, bindSwitches, isOn, onEvent, initials, badge, jsonHTML, copy, pager, avatarHTML, chatStateIcons, messageText,
} from './core.js';

const EVENTS = ['connection', 'qr', 'messages.upsert', 'messages.status', 'messages.update', 'chats.upsert', 'contacts.upsert',
  'lid.mapping', 'labels.edit', 'labels.association', 'groups.upsert', 'history.progress', 'call', 'presence'];

// ================= lista =================
export async function instancesPage({ page, params, onCleanup }) {
  let view = lsGet('wosch-inst-view') || 'lista';
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Números conectados</span><h1>Instâncias</h1>
    <p>Cada instância é um número de WhatsApp. Conecte por QR code ou código de pareamento.</p></div>
    <button class="btn" id="new-inst"><span class="plus">+</span>Nova instância</button></div>
    <div class="filters mb"><div class="tabs" id="st-tabs">
      <button data-st="" class="active">Todas</button><button data-st="connected">Conectadas</button>
      <button data-st="pairing">Pareando</button><button data-st="disconnected">Desligadas</button><button data-st="logged_out">Deslogadas</button></div>
      <input class="input" id="inst-q" type="search" placeholder="Buscar por nome ou número" aria-label="Buscar instância" style="margin-left:auto">
      <div class="view-toggle" role="group" aria-label="Visualização">
        <button data-v="lista" aria-label="Ver em lista" title="Lista">${icon('list', 15, 1.8)}</button>
        <button data-v="cards" aria-label="Ver em cards" title="Cards">${icon('cards', 15, 1.6)}</button></div></div>
    <div id="inst-summary" class="kpis mb"></div>
    <div id="inst-list"><div class="spinner"></div></div>`;
  let all = [], st = '';
  const name = (i) => i.push_name || i.name;
  const summary = () => {
    const sum = (k) => all.reduce((a, i) => a + (i[k] || 0), 0);
    const conn = all.filter((i) => i.status === 'connected').length;
    const contacts = sum('contacts'), rel = sum('contacts_interacted'), withPhone = sum('contacts_interacted_with_phone');
    document.getElementById('inst-summary').innerHTML = [
      ['Conectadas', `${conn}<small style="font-size:16px;color:var(--muted-2)">/${all.length}</small>`, 'o-folder'],
      ['Conversas', fmtNum(sum('chats')), 'o-chart'],
      ['Contatos', `${fmtNum(contacts)}<small style="font-size:14px;color:var(--muted-2)"> · ${rel ? Math.round((withPhone / rel) * 100) : 0}% c/ número</small>`, 'o-people'],
      ['Mensagens hoje', fmtNum(sum('messages_today')), 'o-check'],
      ['Envios hoje', fmtNum(sum('sent_today')), 'o-gear'],
    ].map(([t, v, o]) => `<div class="kpi"><div class="kpi-top"><span>${t}</span><span class="obj ${o}" style="width:30px;height:30px"></span></div><div class="kpi-mid" style="margin-bottom:4px"><strong style="font-size:30px">${v}</strong></div></div>`).join('');
  };
  const render = () => {
    document.querySelectorAll('[data-v]').forEach((b) => b.classList.toggle('active', b.dataset.v === view));
    const q = document.getElementById('inst-q').value.toLowerCase();
    const list = all.filter((i) => (!st || i.status === st) && (!q || i.name.toLowerCase().includes(q) || (i.push_name || '').toLowerCase().includes(q) || (i.phone || '').includes(q.replace(/\D/g, '') || '~')));
    const el = document.getElementById('inst-list');
    el.className = view === 'cards' ? 'inst-grid' : '';
    if (!all.length) {
      el.className = '';
      el.innerHTML = `<div class="card empty"><span class="obj o-folder"></span><h3>Nenhuma instância ainda</h3>
        <p>Crie a primeira e conecte um número por QR code ou código.</p><button class="btn" data-new><span class="plus">+</span>Nova instância</button></div>`;
      el.querySelector('[data-new]').onclick = openCreate;
      return;
    }
    const cov = (i) => (i.contacts_interacted ? Math.round((i.contacts_interacted_with_phone / i.contacts_interacted) * 100) : 0);
    if (view === 'lista') {
      el.innerHTML = `<div class="card" style="padding:10px 8px"><div class="table-wrap"><table class="t"><thead><tr>
        <th>Número</th><th>Status</th><th>Conversas</th><th>Grupos</th><th>Contatos</th><th title="Contatos com interação (agenda, grupos e conversas) que têm número real">Com número</th><th>Msgs hoje</th><th>Envios hoje</th><th>Conectado</th><th></th></tr></thead><tbody>
        ${list.map((i) => `<tr class="click" data-id="${i.id}">
          <td><span class="who">${avatarHTML(i.avatar_url, name(i), 40)}<span><b>${esc(i.name)}</b>
            <small>${i.phone ? esc(fmtPhone(i.phone)) : 'Sem número pareado'}${i.push_name && i.push_name !== i.name ? ' · ' + esc(i.push_name) : ''}</small>
            <small>#${i.id} · ${esc(i.business_name ? 'Business' : i.platform || 'WhatsApp')}${i.worker ? ' · ' + esc(i.worker) : ''}</small></span></span></td>
          <td>${statusBadge(i.status)}${i.status_reason ? `<small style="max-width:180px;white-space:normal">${esc(i.status_reason)}</small>` : ''}</td>
          <td>${fmtNum(i.chats)}</td><td>${fmtNum(i.groups)}</td><td>${fmtNum(i.contacts)}</td>
          <td class="nowrap"><span class="mini-bar"><span style="width:${cov(i)}%"></span></span>${cov(i)}%</td>
          <td>${fmtNum(i.messages_today)}</td><td>${fmtNum(i.sent_today)}</td>
          <td class="small nowrap">${i.status === 'connected' ? fmtAgo(i.connected_at) : '<span class="muted">' + fmtAgo(i.last_seen_at) + '</span>'}</td>
          <td class="right"><button class="icon-btn" data-menu="${i.id}" aria-label="Ações da instância">•••</button></td></tr>`).join('') ||
          '<tr><td colspan="10" class="muted">Nenhuma instância com esse filtro.</td></tr>'}</tbody></table></div></div>`;
    } else {
      el.innerHTML = list.map((i) => `<div class="inst-card" data-id="${i.id}" tabindex="0" role="link" aria-label="Abrir ${esc(i.name)}">
        <div class="top"><span>#${i.id} · ${esc(i.business_name ? 'Business' : i.platform || 'WhatsApp')}</span>
          <button class="icon-btn" data-menu="${i.id}" aria-label="Ações da instância" style="background:transparent;border:0;color:inherit;margin:-7px -7px 0 0">•••</button></div>
        <div class="head-row">${avatarHTML(i.avatar_url, name(i), 44)}<div><h3>${esc(i.name)}</h3>
          <p class="phone">${i.phone ? esc(fmtPhone(i.phone)) : 'Sem número pareado'}${i.push_name ? ' · ' + esc(i.push_name) : ''}</p></div></div>
        <div class="meta"><span>Conversas<b>${fmtNum(i.chats)}</b></span><span>Contatos<b>${fmtNum(i.contacts)}</b></span><span>Msgs hoje<b>${fmtNum(i.messages_today)}</b></span></div>
        <div style="display:flex;justify-content:space-between;font-size:9px;margin-top:16px"><span>Números reais (contatos com interação)</span><b>${cov(i)}%</b></div>
        <div class="bar" style="margin-top:7px"><span style="width:${cov(i)}%"></span></div>
        <div class="foot">${statusBadge(i.status)}<span style="opacity:.8">${i.status === 'connected' ? 'desde ' + fmtAgo(i.connected_at).replace('há ', '') : fmtAgo(i.last_seen_at)}</span></div></div>`).join('') ||
        '<p class="muted">Nenhuma instância com esse filtro.</p>';
    }
    el.querySelectorAll('[data-id]').forEach((c) => {
      c.onclick = (e) => { if (!e.target.closest('[data-menu]')) location.hash = `#/instancias/${c.dataset.id}`; };
      c.onkeydown = (e) => { if (e.key === 'Enter') location.hash = `#/instancias/${c.dataset.id}`; };
    });
    el.querySelectorAll('[data-menu]').forEach((b) => { b.onclick = (e) => { e.stopPropagation(); instanceMenu(b, all.find((i) => i.id === +b.dataset.menu), load); }; });
  };
  const load = async () => { all = (await api('GET', '/instances')).data || []; summary(); render(); };
  document.getElementById('st-tabs').onclick = (e) => {
    const b = e.target.closest('button'); if (!b) return;
    document.querySelectorAll('#st-tabs button').forEach((x) => x.classList.toggle('active', x === b));
    st = b.dataset.st; render();
  };
  document.querySelectorAll('[data-v]').forEach((b) => { b.onclick = () => { view = b.dataset.v; lsSet('wosch-inst-view', view); render(); }; });
  document.getElementById('inst-q').oninput = render;
  const openCreate = () => createModal(load);
  document.getElementById('new-inst').onclick = openCreate;
  await load();
  if (params.get('nova')) openCreate();
  onCleanup(onEvent((ev) => { if (ev.event === 'connection') load(); }));
}

function lsGet(k) { try { return localStorage.getItem(k); } catch { return null; } }
function lsSet(k, v) { try { localStorage.setItem(k, v); } catch { /* sem storage */ } }

function instanceMenu(anchor, inst, reload) {
  actionMenu(anchor, [
    { label: 'Abrir', icon: 'eye', onClick: () => (location.hash = `#/instancias/${inst.id}`) },
    { label: inst.jid ? 'Religar' : 'Conectar', icon: 'qr', onClick: () => connectModal(inst, reload) },
    { label: 'Configurações', icon: 'edit', onClick: () => (location.hash = `#/instancias/${inst.id}/config`) },
    { label: 'Reiniciar conexão', icon: 'refresh', onClick: () => runAction(inst, 'restart', reload) },
    '-',
    { label: 'Desligar', icon: 'power', onClick: () => runAction(inst, 'disconnect', reload) },
    { label: 'Deslogar número', icon: 'logout', danger: true, onClick: () => runAction(inst, 'logout', reload) },
    { label: 'Excluir instância', icon: 'trash', danger: true, onClick: () => runAction(inst, 'delete', reload) },
  ]);
}

async function runAction(inst, action, reload) {
  const texts = {
    logout: ['Deslogar número', `O aparelho será removido do WhatsApp de <b>${esc(inst.name)}</b>. Para voltar, será preciso ler um novo QR code.`, 'Deslogar', true],
    delete: ['Excluir instância', `Isto desloga o número e apaga <b>todas as conversas, contatos e mensagens</b> de ${esc(inst.name)}. Não dá para desfazer.`, 'Excluir tudo', true],
    disconnect: ['Desligar instância', `A conexão de ${esc(inst.name)} será pausada, mas a sessão continua salva. Use “Religar” para voltar sem QR code.`, 'Desligar', false],
  };
  if (texts[action]) {
    const [title, text, confirm, danger] = texts[action];
    if (!(await confirmDialog({ title, text, confirm, danger }))) return;
  }
  try {
    if (action === 'delete') { await api('DELETE', `/instances/${inst.id}`); toast('Exclusão iniciada'); location.hash = '#/instancias'; }
    else { await api('POST', `/instances/${inst.id}/${action}`); toast({ restart: 'Reconectando…', disconnect: 'Instância desligada', logout: 'Número deslogado' }[action]); }
    reload?.();
  } catch (e) { toastErr(e); }
}

function createModal(reload) {
  const m = modal({
    title: 'Nova instância', eyebrow: 'Conectar um número',
    body: `<div class="field"><label for="ni-name">Nome da instância</label><input class="input" id="ni-name" placeholder="Ex.: Comercial, Suporte, Loja Centro" maxlength="60"></div>
      <div class="field"><label for="ni-days">Histórico a sincronizar</label><select class="input" id="ni-days">
        <option value="30">30 dias</option><option value="90">90 dias</option><option value="180" selected>180 dias (padrão)</option><option value="365">365 dias</option></select>
        <small>Quantos dias de conversas pedir ao celular no pareamento. Quem decide quanto envia é o celular.</small></div>
      <div class="field"><label for="ni-hook">Webhook (opcional)</label><input class="input" id="ni-hook" placeholder="https://seu-sistema.com/webhooks/whatsapp"></div>`,
    foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn" id="ni-save">Criar e conectar</button>`,
  });
  m.el.querySelector('#ni-save').onclick = async () => {
    const name = m.el.querySelector('#ni-name').value.trim();
    if (!name) { toast('Dê um nome para a instância', 'err'); return; }
    const hook = m.el.querySelector('#ni-hook').value.trim();
    try {
      const inst = await api('POST', '/instances', { name, history_days: +m.el.querySelector('#ni-days').value, settings: hook ? { webhook_url: hook } : undefined });
      m.close();
      toast('Instância criada');
      await reload?.();
      connectModal(inst, reload);
    } catch (e) { toastErr(e); }
  };
}

// ================= conectar (QR / código) =================
export function connectModal(inst, reload) {
  let method = 'qr', poll = null, off = null;
  const m = modal({
    title: `Conectar ${inst.name}`, eyebrow: 'Pareamento', wide: false,
    body: `<div class="connect-choice">
        <button data-m="qr" class="active"><span style="color:var(--cor)">${icon('qr', 20)}</span><b>QR code</b><small>Abra o WhatsApp no celular e leia o código.</small></button>
        <button data-m="code"><span style="color:var(--cor)">${icon('hash', 20)}</span><b>Código no número</b><small>Receba um código de 8 caracteres para digitar no celular.</small></button></div>
      <div id="cm-phone" class="field" hidden><label for="cm-ph">Número com DDI e DDD</label><input class="input" id="cm-ph" inputmode="numeric" placeholder="5541999999999" value="${esc(inst.phone || '')}"></div>
      <div id="cm-area"><div class="alert info">${icon('phone', 15)}<span>No celular: <b>WhatsApp → Configurações → Aparelhos conectados → Conectar um aparelho</b>.</span></div></div>`,
    foot: `<button class="btn sec" data-close>Fechar</button><button class="btn" id="cm-go">Gerar QR code</button>`,
    onClose: () => { clearInterval(poll); off?.(); reload?.(); },
  });
  const area = m.el.querySelector('#cm-area');
  const go = m.el.querySelector('#cm-go');
  m.el.querySelectorAll('[data-m]').forEach((b) => {
    b.onclick = () => {
      method = b.dataset.m;
      m.el.querySelectorAll('[data-m]').forEach((x) => x.classList.toggle('active', x === b));
      m.el.querySelector('#cm-phone').hidden = method !== 'code';
      go.textContent = method === 'qr' ? 'Gerar QR code' : 'Gerar código';
    };
  });
  const show = (d) => {
    if (d.status === 'already_paired') { success('A instância já estava pareada e foi religada.'); return; }
    if (method === 'code' && d.pair_code) {
      area.innerHTML = `<div class="qr-box"><span class="pair-code">${esc(d.pair_code.slice(0, 4))}-${esc(d.pair_code.slice(4))}</span>
        <ol class="steps"><li>No celular, abra <b>Aparelhos conectados → Conectar um aparelho</b>.</li><li>Toque em <b>Conectar com número de telefone</b>.</li><li>Digite o código acima.</li></ol>
        <span class="muted small" style="display:flex;gap:8px;align-items:center"><span class="spinner" style="width:14px;height:14px"></span>Aguardando confirmação no celular…</span></div>`;
    } else if (d.qr_png_base64) {
      area.innerHTML = `<div class="qr-box"><img src="data:image/png;base64,${d.qr_png_base64}" alt="QR code para conectar o WhatsApp">
        <span class="muted small" style="display:flex;gap:8px;align-items:center"><span class="spinner" style="width:14px;height:14px"></span>O código renova sozinho. Aguardando leitura…</span></div>`;
    }
  };
  const success = (msg) => {
    clearInterval(poll);
    area.innerHTML = `<div class="qr-box"><span style="display:grid;place-items:center;width:64px;height:64px;border-radius:20px;background:var(--ok-bg);color:var(--ok-dot)">${icon('check', 30, 2.4)}</span>
      <h3 style="margin:0;font-weight:500">Número conectado!</h3><p class="muted small" style="margin:0;text-align:center">${esc(msg)}<br>O histórico começa a chegar em instantes.</p></div>`;
    go.hidden = true;
  };
  off = onEvent((ev) => {
    if (ev.instance_id !== inst.id) return;
    if (ev.event === 'qr' && ev.data) show(ev.data);
    if (ev.event === 'connection' && ev.data?.status === 'connected') success(`${ev.data.push_name || ''} ${ev.data.jid ? '· ' + fmtPhone(ev.data.jid.split('@')[0]) : ''}`);
  });
  go.onclick = async () => {
    const phone = m.el.querySelector('#cm-ph').value.replace(/\D/g, '');
    if (method === 'code' && phone.length < 10) { toast('Informe o número com DDI e DDD', 'err'); return; }
    go.disabled = true;
    area.innerHTML = '<div class="qr-box"><div class="spinner"></div><span class="muted small">Conectando aos servidores do WhatsApp…</span></div>';
    try {
      const d = await api('POST', `/instances/${inst.id}/connect`, { method, phone });
      show(d);
      clearInterval(poll);
      poll = setInterval(async () => {
        try { show(await api('GET', `/instances/${inst.id}/qr`)); } catch (e) {
          if (e.status === 409 && /conectada/.test(e.message)) success('Pareamento concluído.');
        }
      }, 4000);
    } catch (e) { area.innerHTML = `<div class="alert err">${esc(e.message)}</div>`; }
    go.disabled = false;
  };
}

// ================= detalhe =================
const TABS = [['geral', 'Visão geral'], ['config', 'Configurações'], ['conversas', 'Conversas'], ['status', 'Status'], ['canais', 'Canais'], ['contatos', 'Contatos'],
  ['grupos', 'Grupos'], ['etiquetas', 'Etiquetas'], ['enviar', 'Testar envio'], ['eventos', 'Eventos']];

export async function instanceDetailPage(ctx, id, tab) {
  const { page, onCleanup } = ctx;
  let inst;
  try { inst = await api('GET', `/instances/${id}`); } catch (e) { page.innerHTML = `<div class="card empty"><h3>${esc(e.message)}</h3><a href="#/instancias">Voltar</a></div>`; return; }
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow"><a href="#/instancias" style="color:inherit">Instâncias</a> / #${inst.id}</span>
    <h1 style="display:flex;align-items:center;gap:14px;flex-wrap:wrap">${avatarHTML(inst.avatar_url ? inst.avatar_url + '?full=true' : '', inst.push_name || inst.name, 52)}${esc(inst.name)} <span id="st-badge">${statusBadge(inst.status)}</span></h1>
    <p>${inst.phone ? esc(fmtPhone(inst.phone)) : 'Sem número pareado'}${inst.push_name ? ' · ' + esc(inst.push_name) : ''}${inst.business_name ? ' · ' + esc(inst.business_name) : ''}
    ${inst.status_reason ? ` · <span style="color:var(--err)">${esc(inst.status_reason)}</span>` : ''}</p></div>
    <div class="btns">${inst.status === 'connected' ? '' : `<button class="btn" id="d-connect">${icon('qr', 15)}${inst.jid ? 'Religar' : 'Conectar'}</button>`}
      <button class="btn sec" id="d-menu">Ações ${icon('chev', 13, 2)}</button></div></div>
    <div class="tabs mb" id="d-tabs" role="tablist">${TABS.map(([k, l]) => `<button role="tab" data-t="${k}" class="${k === tab ? 'active' : ''}">${l}</button>`).join('')}</div>
    <div id="tab"></div>`;
  const reload = () => instanceDetailPage(ctx, id, tab);
  document.getElementById('d-connect')?.addEventListener('click', () => connectModal(inst, reload));
  document.getElementById('d-menu').onclick = (e) => instanceMenu(e.currentTarget, inst, reload);
  document.getElementById('d-tabs').onclick = (e) => { const b = e.target.closest('[data-t]'); if (b) location.hash = `#/instancias/${id}/${b.dataset.t}`; };
  onCleanup(onEvent((ev) => {
    if (ev.instance_id === id && ev.event === 'connection') {
      document.getElementById('st-badge').innerHTML = statusBadge(ev.data.status);
      if (['connected', 'logged_out'].includes(ev.data.status) && tab === 'geral') reload();
    }
  }));
  const el = document.getElementById('tab');
  const fns = { geral: tabGeral, config: tabConfig, conversas: tabChats, status: tabStatus, canais: tabChannels, contatos: tabContacts, grupos: tabGroups, etiquetas: tabLabels, enviar: tabSend, eventos: tabEvents };
  await (fns[tab] || tabGeral)(el, inst, ctx);
}

function tabGeral(el, inst) {
  const cov = inst.contacts ? Math.round((inst.contacts_with_phone / inst.contacts) * 100) : 0;
  el.innerHTML = `<div class="kpis mb">
      ${[['Conversas', inst.chats, 'o-chart'], ['Contatos', inst.contacts, 'o-people'], ['Com número real', inst.contacts_with_phone, 'o-check'], ['Envios hoje', inst.sent_today, 'o-folder']]
        .map(([t, v, o]) => `<div class="kpi"><div class="kpi-top"><span>${t}</span><span class="obj ${o}" style="width:34px;height:34px"></span></div><div class="kpi-mid"><strong>${fmtNum(v)}</strong></div></div>`).join('')}
    </div>
    <div class="grid cols-2">
      <section class="card"><h2>Dados da conexão</h2><div class="kv mt">
        <div>Status</div><div>${statusBadge(inst.status)}</div>
        <div>Número</div><div>${inst.phone ? esc(fmtPhone(inst.phone)) : '—'}</div>
        <div>JID</div><div class="mono small">${esc(inst.jid || '—')}</div>
        <div>LID</div><div class="mono small">${esc(inst.lid || '—')}</div>
        <div>Plataforma</div><div>${esc(inst.platform || '—')}</div>
        <div>Engine</div><div>${inst.worker ? esc(inst.worker) + (inst.engine_online ? ' ' + badge('ok', 'ativo') : ' ' + badge('off', 'sem lease')) : '—'}</div>
        <div>Conectado em</div><div>${fmtDate(inst.connected_at)}</div>
        <div>Última atividade</div><div>${fmtAgo(inst.last_seen_at)}</div>
        <div>Criado por</div><div>${esc(inst.created_by_name || '—')} · ${fmtDate(inst.created_at, false)}</div></div></section>
      <section class="card"><h2>Cobertura de números</h2><p class="sub">Quantos contatos têm número real, por tipo. O WhatsApp esconde o número de quem você nunca interagiu.</p>
        <div id="g-cov" class="mt"><div class="spinner"></div></div>
        <div class="btns mt"><button class="btn sec sm" id="g-sync-c">${icon('refresh', 13)}Ressincronizar contatos</button><button class="btn sec sm" id="g-sync-g">${icon('refresh', 13)}Ressincronizar grupos</button>
          <button class="btn sec sm" id="g-sync-a">${icon('refresh', 13)}Arquivadas, fixadas e etiquetas</button></div></section>
    </div>`;
  el.querySelector('#g-sync-c').onclick = () => api('POST', `/instances/${inst.id}/sync/contacts`).then(() => toast('Sincronização de contatos iniciada')).catch(toastErr);
  api('GET', `/instances/${inst.id}/coverage`).then((c) => {
    const bar = (p) => `<div class="progress" style="flex:1"><span style="width:${p}%"></span></div>`;
    el.querySelector('#g-cov').innerHTML = `<div style="display:flex;align-items:baseline;gap:8px;margin-bottom:6px"><strong style="font-size:36px;font-weight:400;letter-spacing:-2px">${c.relevant.percent}%</strong>
        <span class="muted small">${fmtNum(c.relevant.with_phone)} de ${fmtNum(c.relevant.total)} contatos com interação têm número real</span></div>
      ${c.categories.map((r) => `<div style="padding:12px 0;border-top:1px solid var(--linha)"><div style="display:flex;justify-content:space-between;font-size:11px;margin-bottom:7px">
        <span><b style="font-weight:500">${esc(r.label)}</b><small class="muted" style="display:block;font-size:9px;margin-top:3px">${esc(r.hint)}</small></span>
        <span class="nowrap"><b style="font-weight:600">${r.percent}%</b> <span class="muted small">${fmtNum(r.with_phone)}/${fmtNum(r.total)}</span></span></div>${bar(r.percent)}</div>`).join('')}
      <div class="alert info mt"><span><b>${fmtNum(c.passing.total)} vistos de passagem</b> ficam fora da conta: ${esc(c.passing.hint)}
        <a href="#/instancias/${inst.id}/contatos">Ver em Contatos</a>.</span></div>`;
  }).catch(() => { el.querySelector('#g-cov').innerHTML = '<p class="muted small">Não foi possível calcular a cobertura.</p>'; });
  el.querySelector('#g-sync-a').onclick = () => api('POST', `/instances/${inst.id}/sync/appstate`).then(() => toast('Ressincronizando arquivadas, fixadas, silenciadas e etiquetas')).catch(toastErr);
  el.querySelector('#g-sync-g').onclick = () => api('POST', `/instances/${inst.id}/sync/groups`).then((r) => toast(`${r.length} grupos sincronizados`)).catch(toastErr);
}

function tabConfig(el, inst) {
  const s = inst.settings;
  const sw = (id, on, title, desc) => `<div class="switch-row"><span><b>${title}</b><small>${desc}</small></span>${switchHTML(id, on, title)}</div>`;
  el.innerHTML = `<div class="grid cols-2">
    <section class="card"><h2>Geral</h2><p class="sub">Identificação e histórico.</p><div class="mt">
      <div class="field"><label for="c-name">Nome</label><input class="input" id="c-name" value="${esc(inst.name)}"></div>
      <div class="field"><label for="c-days">Dias de histórico</label><input class="input" id="c-days" type="number" min="1" max="365" value="${inst.history_days}">
        <small>Usado no próximo pareamento e como filtro padrão das listagens (180 dias).</small></div>
      <div class="field"><label for="c-proxy">Proxy (opcional)</label><input class="input" id="c-proxy" placeholder="socks5://usuario:senha@ip:porta" value="${esc(inst.proxy_url || '')}">
        <small>Um IP diferente por número reduz o risco de bloqueio. Exige reiniciar a conexão.</small></div></div>
      <h2 class="mt">Comportamento</h2><div class="mt">
      ${sw('c-reject', s.reject_calls, 'Rejeitar ligações', 'Recusa chamadas de voz e vídeo automaticamente.')}
      <div class="field" style="margin-top:8px"><label for="c-rejmsg">Mensagem ao rejeitar</label><input class="input" id="c-rejmsg" value="${esc(s.reject_call_message)}" placeholder="Não atendemos ligações, envie uma mensagem."></div>
      ${sw('c-online', s.always_online, 'Sempre online', 'Mantém o status “online”. Desligado, o celular continua recebendo notificações.')}
      ${sw('c-read', s.read_messages, 'Marcar como lidas', 'Envia confirmação de leitura (azul) assim que a mensagem chega.')}
      ${sw('c-igroups', s.ignore_groups, 'Ignorar grupos', 'Não grava nem envia webhook de mensagens de grupos.')}
      ${sw('c-istatus', s.ignore_status, 'Ignorar status', 'Ignora atualizações de status (stories).')}
      ${sw('c-ichannels', s.ignore_channels, 'Ignorar canais', 'Ignora mensagens de canais (newsletters).')}
      ${sw('c-full', s.sync_full_history, 'Pedir histórico completo', 'Solicita ao celular o histórico completo no pareamento.')}
      ${sw('c-raw', s.store_raw, 'Guardar mensagem original', 'Necessário para baixar mídias depois e para reprocessar.')}</div></section>
    <div style="display:flex;flex-direction:column;gap:18px">
    <section class="card"><h2>Webhook</h2><p class="sub">Eventos enviados por POST, assinados com HMAC-SHA256 no header X-Wosch-Signature.</p><div class="mt">
      <div class="field"><label for="c-hook">URL</label><input class="input" id="c-hook" value="${esc(s.webhook_url)}" placeholder="https://seu-sistema.com/webhooks/whatsapp"></div>
      <div class="field"><label for="c-secret">Segredo da assinatura</label><input class="input mono" id="c-secret" value="${esc(s.webhook_secret)}"><small>Deixe como está para manter o atual.</small></div>
      <span class="lbl">Eventos</span><div class="checks mt" style="margin-top:8px">${EVENTS.map((e) => `<label class="check"><input type="checkbox" value="${e}" ${s.webhook_events?.includes(e) ? 'checked' : ''}>${e}</label>`).join('')}</div>
      <div class="btns mt"><button class="btn sec sm" id="c-test">${icon('send', 13)}Testar webhook</button><span id="c-test-res" class="small muted"></span></div></div></section>
    <section class="card"><h2>Anti-ban e ritmo de envio</h2><p class="sub">Cada número envia um de cada vez, na ordem, dentro destes limites.</p><div class="form-grid mt">
      <div class="field"><label for="c-rpm">Mensagens por minuto</label><input class="input" id="c-rpm" type="number" min="1" max="120" value="${s.rate_per_minute}"></div>
      <div class="field"><label for="c-daily">Limite por dia</label><input class="input" id="c-daily" type="number" min="0" value="${s.daily_limit}"><small>0 = sem limite</small></div>
      <div class="field"><label for="c-jmin">Atraso mínimo (ms)</label><input class="input" id="c-jmin" type="number" min="0" value="${s.jitter_min_ms}"></div>
      <div class="field"><label for="c-jmax">Atraso máximo (ms)</label><input class="input" id="c-jmax" type="number" min="0" value="${s.jitter_max_ms}"></div></div>
      ${sw('c-typing', s.typing_simulation, 'Simular digitação', 'Mostra “digitando…” / “gravando áudio…” durante o atraso antes de cada envio.')}
      <div class="alert warn mt"><span>Disparo para quem não tem seu número salvo é a principal causa de banimento. Comece devagar em números novos.</span></div></section>
    </div></div>
    <div class="btns mt" style="justify-content:flex-end"><span id="c-msg" class="small muted"></span><button class="btn" id="c-save">${icon('check', 15, 2)}Salvar configurações</button></div>`;
  bindSwitches(el);
  el.querySelector('#c-test').onclick = async () => {
    const res = el.querySelector('#c-test-res');
    res.textContent = 'Enviando…';
    try { const r = await api('POST', `/instances/${inst.id}/webhook/test`); res.innerHTML = r.ok ? `${badge('ok', 'HTTP ' + r.status_code)} ${r.latency_ms} ms` : `${badge('err', r.status_code || 'falhou')} ${esc(r.error || '')}`; }
    catch (e) { res.textContent = e.message; }
  };
  el.querySelector('#c-save').onclick = async () => {
    const v = (id) => el.querySelector('#' + id).value;
    const body = {
      name: v('c-name'), history_days: +v('c-days'), proxy_url: v('c-proxy'),
      settings: {
        webhook_url: v('c-hook').trim(), webhook_secret: v('c-secret'), webhook_events: [...el.querySelectorAll('.checks input:checked')].map((i) => i.value),
        reject_calls: isOn(el, 'c-reject'), reject_call_message: v('c-rejmsg'), always_online: isOn(el, 'c-online'), read_messages: isOn(el, 'c-read'),
        ignore_groups: isOn(el, 'c-igroups'), ignore_status: isOn(el, 'c-istatus'), ignore_channels: isOn(el, 'c-ichannels'),
        sync_full_history: isOn(el, 'c-full'), store_raw: isOn(el, 'c-raw'), rate_per_minute: +v('c-rpm'), daily_limit: +v('c-daily'),
        jitter_min_ms: +v('c-jmin'), jitter_max_ms: +v('c-jmax'), typing_simulation: isOn(el, 'c-typing'),
      },
    };
    try {
      const r = await api('PATCH', `/instances/${inst.id}`, body);
      toast(r.applied_live ? 'Salvo e aplicado na hora' : 'Configurações salvas');
      el.querySelector('#c-msg').textContent = r.restart_required ? 'Proxy alterado: reinicie a conexão para aplicar.' : '';
    } catch (e) { toastErr(e); }
  };
}

async function tabChats(el, inst) {
  el.innerHTML = `<div class="card"><div class="chat-layout">
    <div><div class="filters mb"><input class="input" id="ch-q" type="search" placeholder="Buscar conversa" aria-label="Buscar conversa" style="flex:1">
      <select class="input" id="ch-kind" aria-label="Tipo"><option value="private,group">Privadas e grupos</option><option value="private">Privadas</option><option value="group">Grupos</option></select>
      <select class="input" id="ch-state" aria-label="Estado"><option value="">Todos os estados</option><option value="not_archived">Não arquivadas</option><option value="archived">Arquivadas</option><option value="pinned">Fixadas</option><option value="muted">Silenciadas</option><option value="unread">Não lidas</option></select>
      <select class="input" id="ch-days" aria-label="Período"><option value="30">30 dias</option><option value="90">90 dias</option><option value="180" selected>180 dias</option><option value="365">365 dias</option></select></div>
      <div class="chat-list" id="ch-list"></div><div class="load-more"><button class="btn ghost" data-more hidden>Carregar mais</button></div></div>
    <div id="ch-view"><div class="empty"><span class="obj o-chart"></span><h3>Selecione uma conversa</h3><p>Últimos 180 dias por padrão, ordenados pela mensagem mais recente.</p></div></div>
  </div></div>`;
  const list = el.querySelector('#ch-list');
  const pg = pager(el, (cursor) => {
    const q = new URLSearchParams({ limit: 40, days: el.querySelector('#ch-days').value });
    const kind = el.querySelector('#ch-kind').value; if (kind) q.set('kind', kind);
    const state = el.querySelector('#ch-state').value; if (state) q.set('state', state);
    const s = el.querySelector('#ch-q').value.trim(); if (s) q.set('q', s);
    if (cursor) q.set('cursor', cursor);
    return api('GET', `/instances/${inst.id}/chats?${q}`);
  }, (rows, reset) => {
    if (reset) list.innerHTML = rows.length ? '' : '<p class="muted small" style="padding:10px">Nenhuma conversa neste período.</p>';
    list.insertAdjacentHTML('beforeend', rows.map((c) => {
      const name = c.name || (c.phone ? fmtPhone(c.phone) : c.jid.split('@')[0]);
      return `<div class="chat-item ${c.archived ? 'archived' : ''}" data-chat="${c.id}" tabindex="0">${avatarHTML(c.avatar_url, name, 40, c.kind === 'group')}
        <span class="info"><b><span class="nm">${esc(name)}</span>${chatStateIcons(c)}</b><span>${esc(c.last_message_preview || '')}</span>
        ${c.labels?.length ? `<span>${c.labels.map((l) => `<em class="tag cor" style="font-style:normal">${esc(l)}</em>`).join('')}</span>` : ''}</span>
        <span class="side">${fmtAgo(c.last_message_at)}${c.unread_count ? `<br><span class="unread">${c.unread_count}</span>` : ''}${!c.phone && c.kind === 'private' ? '<br><span class="tag" title="Número oculto pelo WhatsApp">LID</span>' : ''}</span></div>`;
    }).join(''));
    list.querySelectorAll('[data-chat]').forEach((it) => { it.onclick = () => { list.querySelectorAll('.chat-item').forEach((x) => x.classList.toggle('active', x === it)); openChat(el.querySelector('#ch-view'), inst, +it.dataset.chat); }; });
  });
  let t;
  el.querySelector('#ch-q').oninput = () => { clearTimeout(t); t = setTimeout(pg.reload, 300); };
  el.querySelector('#ch-kind').onchange = pg.reload;
  el.querySelector('#ch-state').onchange = pg.reload;
  el.querySelector('#ch-days').onchange = pg.reload;
  await pg.reload();
}

async function openChat(view, inst, chatId, { channel = false } = {}) {
  view.innerHTML = '<div class="spinner"></div>';
  const d = await api('GET', `/instances/${inst.id}/chats/${chatId}`);
  const c = d.chat;
  const name = c.name || (c.phone ? fmtPhone(c.phone) : c.jid);
  view.innerHTML = `<div class="card-head" style="margin-bottom:12px"><div style="display:flex;gap:12px;align-items:center">${avatarHTML(c.avatar_url + '?full=true', name, 46, c.kind === 'group')}
      <div><h2>${esc(name)}${chatStateIcons(c)}</h2><p class="sub mono">${esc(d.aliases.join(' · '))}</p>
      ${c.labels?.length ? `<p class="sub">${c.labels.map((l) => `<span class="tag cor">${esc(l)}</span>`).join('')}</p>` : ''}</div></div>
    <div class="btns">${channel ? `<button class="btn sec sm" id="cv-sync">${icon('refresh', 13)}Buscar posts recentes</button>` : `<button class="btn sec sm" id="cv-hist">${icon('download', 13)}Buscar mais antigas</button>`}</div></div>
    ${d.participants ? `<details class="mb"><summary class="small" style="cursor:pointer">${d.participants.length} participantes</summary><div class="table-wrap mt"><table class="t"><thead><tr><th>Participante</th><th>Número</th><th>Função</th></tr></thead><tbody>
      ${d.participants.map((p) => `<tr><td><span style="display:flex;gap:10px;align-items:center">${avatarHTML(p.avatar_url, p.name || p.phone || '?', 28)}<span><b>${esc(p.name || '—')}</b><small class="mono">${esc((p.lid || p.jid).split('@')[0])}</small></span></span></td><td>${p.phone ? esc(fmtPhone(p.phone)) : `<span class="muted">${esc(p.phone_masked || 'oculto')}</span>`}</td><td>${esc(p.role)}</td></tr>`).join('')}</tbody></table></div></details>` : ''}
    <div class="msgs" id="cv-msgs"></div><div class="load-more"><button class="btn ghost" data-more hidden>Carregar anteriores</button></div>`;
  view.querySelector('#cv-sync')?.addEventListener('click', async () => {
    try { const r = await api('POST', `/instances/${inst.id}/channels/${encodeURIComponent(c.jid)}/sync`, { count: 50 }); toast(`${r.fetched} posts carregados`); setTimeout(() => openChat(view, inst, chatId, { channel }), 1500); } catch (e) { toastErr(e); }
  });
  if (view.querySelector('#cv-hist')) view.querySelector('#cv-hist').onclick = () => api('POST', `/instances/${inst.id}/chats/${chatId}/history`, { count: 100 }).then(() => toast('Pedido enviado ao celular')).catch(toastErr);
  const box = view.querySelector('#cv-msgs');
  const pg = pager(view, (cursor) => api('GET', `/instances/${inst.id}/chats/${chatId}/messages?limit=50${cursor ? '&cursor=' + cursor : ''}`), (rows, reset) => {
    if (reset) box.innerHTML = rows.length ? '' : '<p class="muted small" style="align-self:center">Sem mensagens no período.</p>';
    box.insertAdjacentHTML('beforeend', rows.map((m) => {
      const body = messageText(m);
      const kind = m.type !== 'text' ? `<div class="kind">${esc({ image: '📷 imagem', video: '🎥 vídeo', audio: m.media?.ptt ? '🎤 áudio gravado' : '🎵 áudio', document: '📄 ' + (m.media?.file_name || 'documento'), sticker: 'figurinha', reaction: 'reagiu', location: '📍 localização', poll: '📊 enquete' }[m.type] || m.type)}
        ${m.media ? ` · <a href="/api/v1/instances/${inst.id}/messages/${esc(m.message_id)}/media" target="_blank" rel="noopener">baixar</a>` : ''}</div>` : '';
      return `<div class="msg ${m.from_me ? 'me' : ''} ${m.deleted ? 'deleted' : ''}">${c.kind === 'group' && !m.from_me ? `<div class="who">${esc(m.sender_name || (m.sender_phone ? fmtPhone(m.sender_phone) : (m.sender_jid || '').split('@')[0]))}${m.sender_name && m.sender_phone ? ` <span class="muted" style="font-weight:400">${esc(fmtPhone(m.sender_phone))}</span>` : ''}</div>` : ''}
        ${kind}${body}${m.deleted ? '<i>mensagem apagada</i>' : ''}<div class="meta">${m.edited ? 'editada · ' : ''}${fmtDate(m.timestamp)}${m.status ? ' · ' + ({ sent: '✓', delivered: '✓✓', read: '✓✓ lida', played: '▶ ouvida' }[m.status] || '') : ''}</div></div>`;
    }).join(''));
  });
  await pg.reload();
}

async function tabContacts(el, inst) {
  el.innerHTML = `<div class="card"><div class="card-head"><div><h2>Contatos</h2><p class="sub" id="ct-sum"></p></div>
    <div class="btns"><button class="btn sec sm" id="ct-check">${icon('check', 13)}Verificar números</button>
      <a class="btn sec sm" id="ct-exp" href="/api/v1/instances/${inst.id}/export/contacts?format=csv&origin=interacted">${icon('download', 13)}Contatos CSV</a>
      <a class="btn sec sm" href="/api/v1/instances/${inst.id}/export/chats?format=csv">${icon('download', 13)}Conversas CSV</a>
      <a class="btn sec sm" href="/api/v1/instances/${inst.id}/export/messages?format=csv">${icon('download', 13)}Mensagens CSV</a>
      <a class="btn sec sm" href="/api/v1/instances/${inst.id}/export/groups?format=csv">${icon('download', 13)}Grupos CSV</a></div></div>
    <div class="filters mb"><input class="input" id="ct-q" type="search" placeholder="Buscar nome ou número" aria-label="Buscar contato" style="flex:1">
      <select class="input" id="ct-or" aria-label="Origem"><option value="interacted">Com interação</option><option value="passing">Vistos de passagem</option><option value="">Todos</option></select>
      <select class="input" id="ct-ph" aria-label="Filtro de número"><option value="">Todos</option><option value="true">Com número</option><option value="false">Só LID (número oculto)</option></select>
      <label class="check"><input type="checkbox" id="ct-book">Só agenda</label></div>
    <div class="table-wrap"><table class="t"><thead><tr><th>Contato</th><th>Número</th><th>LID</th><th>Origem do número</th><th>Agenda</th><th>Atualizado</th></tr></thead><tbody id="ct-body"></tbody></table></div>
    <div class="load-more"><button class="btn ghost" data-more hidden>Carregar mais</button></div></div>`;
  const body = el.querySelector('#ct-body');
  const src = { address_book: 'Agenda', history_sync: 'Histórico', message: 'Mensagem', group: 'Grupo', lookup: 'Verificação', pairing: 'Pareamento', jid: 'JID' };
  const pg = pager(el, async (cursor) => {
    const q = new URLSearchParams({ limit: 100 });
    if (el.querySelector('#ct-ph').value) q.set('has_phone', el.querySelector('#ct-ph').value);
    if (el.querySelector('#ct-or').value) q.set('origin', el.querySelector('#ct-or').value);
    el.querySelector('#ct-exp').href = `/api/v1/instances/${inst.id}/export/contacts?format=csv${el.querySelector('#ct-or').value ? '&origin=' + el.querySelector('#ct-or').value : ''}`;
    if (el.querySelector('#ct-book').checked) q.set('in_address_book', 'true');
    const s = el.querySelector('#ct-q').value.trim(); if (s) q.set('q', s);
    if (cursor) q.set('cursor', cursor);
    const r = await api('GET', `/instances/${inst.id}/contacts?${q}`);
    const sm = r.summary;
    el.querySelector('#ct-sum').textContent = `${fmtNum(sm.interacted)} com interação (${sm.interacted ? Math.round((sm.interacted_with_phone / sm.interacted) * 100) : 0}% com número) · ${fmtNum(sm.passing)} vistos de passagem · ${fmtNum(sm.total)} no total`;
    return r;
  }, (rows, reset) => {
    if (reset) body.innerHTML = rows.length ? '' : '<tr><td colspan="6" class="muted">Nenhum contato. Eles chegam após o pareamento.</td></tr>';
    body.insertAdjacentHTML('beforeend', rows.map((c) => `<tr><td><span style="display:flex;gap:10px;align-items:center">${avatarHTML(c.avatar_url, c.saved_name || c.push_name || c.phone || '?', 32)}<span><b>${esc(c.saved_name || c.push_name || c.business_name || '—')}</b>${c.push_name && c.saved_name ? `<small>${esc(c.push_name)}</small>` : ''}</span></span></td>
      <td class="nowrap">${c.phone ? esc(fmtPhone(c.phone)) : `<span class="muted">${esc(c.phone_masked || 'oculto')}</span>`}</td>
      <td class="mono small">${esc(c.lid ? c.lid.split('@')[0] : '—')}</td><td>${c.phone_source ? `<span class="tag">${esc(src[c.phone_source] || c.phone_source)}</span>` : '—'}</td>
      <td>${c.in_address_book ? badge('ok', 'Sim') : '<span class="muted small">não</span>'}</td><td class="small muted">${fmtAgo(c.updated_at)}</td></tr>`).join(''));
  });
  let t;
  el.querySelector('#ct-q').oninput = () => { clearTimeout(t); t = setTimeout(pg.reload, 300); };
  el.querySelector('#ct-ph').onchange = pg.reload;
  el.querySelector('#ct-or').onchange = pg.reload;
  el.querySelector('#ct-book').onchange = pg.reload;
  el.querySelector('#ct-check').onclick = () => {
    const m = modal({
      title: 'Verificar números no WhatsApp', eyebrow: 'Até 500 por vez', wide: true,
      body: `<div class="field"><label for="vk-list">Um número por linha (com DDI e DDD)</label><textarea class="input" id="vk-list" rows="8" placeholder="5541999999999&#10;5511988887777"></textarea>
        <small>Além de dizer quem tem WhatsApp, isto ensina o LID de cada número: chats futuros dessas pessoas chegam com o número real.</small></div><div id="vk-res"></div>`,
      foot: `<button class="btn sec" data-close>Fechar</button><button class="btn" id="vk-go">Verificar</button>`,
    });
    m.el.querySelector('#vk-go').onclick = async () => {
      const phones = m.el.querySelector('#vk-list').value.split(/[\s,;]+/).map((p) => p.replace(/\D/g, '')).filter((p) => p.length >= 8);
      if (!phones.length) return;
      try {
        const r = await api('POST', `/instances/${inst.id}/contacts/check`, { phones });
        m.el.querySelector('#vk-res').innerHTML = `<div class="table-wrap"><table class="t"><thead><tr><th>Número</th><th>WhatsApp</th><th>LID</th></tr></thead><tbody>
          ${r.map((x) => `<tr><td>${esc(x.query)}</td><td>${x.exists ? badge('ok', 'Tem') : badge('off', 'Não tem')}</td><td class="mono small">${esc(x.lid || '—')}</td></tr>`).join('')}</tbody></table></div>`;
      } catch (e) { toastErr(e); }
    };
  };
  await pg.reload();
}

async function tabGroups(el, inst) {
  const r = await api('GET', `/instances/${inst.id}/groups`);
  el.innerHTML = `<div class="card"><div class="card-head"><div><h2>Grupos <span class="pill-count">${r.data.length}</span></h2><p class="sub">Participantes ficam gravados no banco; números aparecem quando o WhatsApp mostra.</p></div>
    <div class="btns"><button class="btn sec sm" id="gr-new"><span class="plus" style="font-size:14px">+</span>Criar grupo</button>
    <a class="btn sec sm" href="/api/v1/instances/${inst.id}/export/groups?format=csv">${icon('download', 13)}Exportar participantes</a></div></div>
    <div class="table-wrap"><table class="t"><thead><tr><th>Grupo</th><th>Participantes</th><th>Com número</th><th>Última mensagem</th><th></th></tr></thead><tbody>
    ${r.data.map((g) => `<tr><td><b>${esc(g.name || '—')}</b><small class="mono">${esc(g.jid)}</small></td><td>${fmtNum(g.participants)}</td>
      <td>${fmtNum(g.participants_with_phone)}</td><td class="small muted">${fmtAgo(g.last_message_at)}</td>
      <td class="right"><button class="icon-btn" data-g="${esc(g.jid)}" aria-label="Ações do grupo">•••</button></td></tr>`).join('') || '<tr><td colspan="5" class="muted">Nenhum grupo sincronizado.</td></tr>'}
    </tbody></table></div></div>`;
  el.querySelectorAll('[data-g]').forEach((b) => {
    b.onclick = () => actionMenu(b, [
      { label: 'Link de convite', icon: 'copy', onClick: async () => { try { const x = await api('GET', `/instances/${inst.id}/groups/${encodeURIComponent(b.dataset.g)}/invite`); copy(x.invite_link); } catch (e) { toastErr(e); } } },
      { label: 'Atualizar participantes', icon: 'refresh', onClick: () => api('GET', `/instances/${inst.id}/groups/${encodeURIComponent(b.dataset.g)}`).then(() => { toast('Grupo atualizado'); tabGroups(el, inst); }).catch(toastErr) },
      '-',
      { label: 'Sair do grupo', icon: 'logout', danger: true, onClick: async () => { if (await confirmDialog({ title: 'Sair do grupo', text: 'A instância vai sair deste grupo.', confirm: 'Sair', danger: true })) api('POST', `/instances/${inst.id}/groups/${encodeURIComponent(b.dataset.g)}/leave`).then(() => toast('Saiu do grupo')).catch(toastErr); } },
    ]);
  });
  el.querySelector('#gr-new').onclick = () => {
    const m = modal({
      title: 'Criar grupo', body: `<div class="field"><label for="gn-name">Nome (até 25 caracteres)</label><input class="input" id="gn-name" maxlength="25"></div>
        <div class="field"><label for="gn-p">Participantes (um número por linha)</label><textarea class="input" id="gn-p" rows="5"></textarea></div>`,
      foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn" id="gn-go">Criar</button>`,
    });
    m.el.querySelector('#gn-go').onclick = async () => {
      try {
        await api('POST', `/instances/${inst.id}/groups`, { name: m.el.querySelector('#gn-name').value, participants: m.el.querySelector('#gn-p').value.split(/\s+/).filter(Boolean) });
        m.close(); toast('Grupo criado'); setTimeout(() => tabGroups(el, inst), 1500);
      } catch (e) { toastErr(e); }
    };
  };
}

async function tabLabels(el, inst) {
  const r = await api('GET', `/instances/${inst.id}/labels`);
  el.innerHTML = `<div class="card"><div class="card-head"><div><h2>Etiquetas</h2><p class="sub">${esc(r.note)}. Sincronizadas automaticamente pelo app do celular.</p></div>
    <a class="btn sec sm" href="/api/v1/instances/${inst.id}/export/labels?format=csv">${icon('download', 13)}Exportar CSV</a></div>
    <div class="table-wrap"><table class="t"><thead><tr><th>Etiqueta</th><th>ID</th><th>Conversas</th><th>Status</th></tr></thead><tbody>
    ${r.data.map((l) => `<tr><td><b>${esc(l.name)}</b></td><td class="mono small">${esc(l.label_id)}</td><td>${fmtNum(l.chats)}</td><td>${l.deleted ? badge('off', 'Excluída') : badge('ok', 'Ativa')}</td></tr>`).join('') ||
      '<tr><td colspan="4" class="muted">Nenhuma etiqueta. Elas só existem em contas WhatsApp Business.</td></tr>'}</tbody></table></div></div>`;
}

function tabSend(el, inst) {
  el.innerHTML = `<div class="grid cols-2"><section class="card"><h2>Testar envio</h2><p class="sub">Usa o mesmo endpoint da API, com a fila e o ritmo anti-ban da instância.</p><div class="mt">
    <div class="form-grid"><div class="field"><label for="ts-type">Tipo</label><select class="input" id="ts-type">
      <option value="text">Texto</option><option value="image">Imagem</option><option value="video">Vídeo</option><option value="audio">Áudio</option>
      <option value="document">Documento</option><option value="location">Localização</option><option value="contact">Contato</option><option value="poll">Enquete</option></select></div>
    <div class="field"><label for="ts-to">Para (número ou JID)</label><input class="input" id="ts-to" placeholder="5541999999999"></div></div>
    <div class="field"><label for="ts-body">Corpo JSON</label><textarea class="input" id="ts-body" rows="9"></textarea></div>
    <button class="btn" id="ts-go">${icon('send', 14)}Enviar</button></div></section>
    <section class="card"><h2>Resposta</h2><p class="sub">Exatamente o que a API devolve.</p><pre class="code mt" id="ts-res">—</pre></section></div>`;
  const tpl = {
    text: { text: 'Olá! Mensagem de teste da Wosch WA.' },
    image: { media: { url: 'https://picsum.photos/800/600', caption: 'Imagem de teste' } },
    video: { media: { url: 'https://exemplo.com/video.mp4', caption: 'Vídeo' } },
    audio: { media: { url: 'https://exemplo.com/audio.mp3', ptt: true } },
    document: { media: { url: 'https://exemplo.com/arquivo.pdf', file_name: 'Arquivo.pdf' } },
    location: { location: { latitude: -25.4284, longitude: -49.2733, name: 'Curitiba' } },
    contact: { contact: { name: 'Suporte', phone: '5541999990000' } },
    poll: { poll: { question: 'Qual horário?', options: ['09h', '14h', '17h'], selectable_count: 1 } },
  };
  const type = el.querySelector('#ts-type');
  const setTpl = () => { el.querySelector('#ts-body').value = JSON.stringify(tpl[type.value], null, 2); };
  type.onchange = setTpl; setTpl();
  el.querySelector('#ts-go').onclick = async () => {
    const out = el.querySelector('#ts-res');
    let body;
    try { body = JSON.parse(el.querySelector('#ts-body').value || '{}'); } catch { toast('JSON inválido', 'err'); return; }
    body.to = el.querySelector('#ts-to').value;
    out.textContent = 'Enviando…';
    const t0 = performance.now();
    const res = await api('POST', `/instances/${inst.id}/messages/${type.value}`, body, { raw: true });
    const data = await res.json().catch(() => null);
    out.innerHTML = `<span class="b">HTTP ${res.status}</span> · ${Math.round(performance.now() - t0)} ms\n\n${jsonHTML(data)}`;
  };
}

async function tabEvents(el, inst) {
  el.innerHTML = `<div class="card"><div class="card-head"><h2>Eventos desta instância</h2>
    <select class="input" id="ev-lvl" style="width:auto" aria-label="Nível"><option value="">Todos os níveis</option><option value="info">Info</option><option value="warn">Aviso</option><option value="error">Erro</option></select></div>
    <div class="table-wrap"><table class="t"><thead><tr><th>Quando</th><th>Nível</th><th>Tipo</th><th>Mensagem</th></tr></thead><tbody id="ev-body"></tbody></table></div>
    <div class="load-more"><button class="btn ghost" data-more hidden>Carregar mais</button></div></div>`;
  const body = el.querySelector('#ev-body');
  const lvl = { info: 'info', warn: 'warn', error: 'err' };
  const pg = pager(el, (cursor) => api('GET', `/logs/events?instance_id=${inst.id}&limit=50${el.querySelector('#ev-lvl').value ? '&level=' + el.querySelector('#ev-lvl').value : ''}${cursor ? '&cursor=' + cursor : ''}`), (rows, reset) => {
    if (reset) body.innerHTML = rows.length ? '' : '<tr><td colspan="4" class="muted">Nenhum evento.</td></tr>';
    body.insertAdjacentHTML('beforeend', rows.map((e) => `<tr><td class="small nowrap">${fmtDate(e.created_at)}</td><td>${badge(lvl[e.level] || 'off', e.level)}</td><td><span class="tag">${esc(e.type)}</span></td>
      <td>${esc(e.message)}${e.data ? `<small class="mono">${esc(JSON.stringify(e.data))}</small>` : ''}</td></tr>`).join(''));
  });
  el.querySelector('#ev-lvl').onchange = pg.reload;
  await pg.reload();
}

// ================= Status (stories) =================
async function tabStatus(el, inst) {
  el.innerHTML = `<div class="card"><div class="card-head"><div><h2>Status</h2><p class="sub">Stories dos seus contatos e os seus. O WhatsApp mantém por 24h; aqui fica o que foi gravado.</p></div>
    <select class="input" id="st-hours" style="width:auto" aria-label="Período"><option value="24">Últimas 24h</option><option value="72">3 dias</option><option value="168">7 dias</option><option value="720">30 dias</option></select></div>
    ${inst.settings.ignore_status ? '<div class="alert warn mb"><span>Esta instância está com <b>Ignorar status</b> ligado em Configurações: novos status não são gravados.</span></div>' : ''}
    <div id="st-list" class="grid cols-3"></div></div>`;
  const load = async () => {
    const box = el.querySelector('#st-list');
    box.innerHTML = '<div class="spinner"></div>';
    const r = await api('GET', `/instances/${inst.id}/stories?hours=${el.querySelector('#st-hours').value}`);
    if (!r.data.length) {
      box.innerHTML = `<div class="empty" style="grid-column:1/-1"><span class="obj o-swatch"></span><h3>Nenhum status no período</h3><p>Status chegam ao vivo enquanto a instância está conectada. O histórico do celular quase não traz status antigos.</p></div>`;
      return;
    }
    box.innerHTML = r.data.map((a, i) => `<button class="chat-item" data-i="${i}" style="border:1px solid var(--borda);background:#fff;text-align:left;width:100%">
      <span style="padding:2px;border-radius:50%;border:2px solid var(--cor);display:inline-flex">${avatarHTML(a.avatar_url, a.name || a.phone || '?', 44)}</span>
      <span class="info"><b><span class="nm">${esc(a.name || (a.phone ? fmtPhone(a.phone) : a.jid.split('@')[0]))}</span></b>
      <span>${a.count} status · ${fmtAgo(a.last_at)}</span></span></button>`).join('');
    box.querySelectorAll('[data-i]').forEach((b) => { b.onclick = () => statusViewer(inst, r.data[+b.dataset.i]); });
  };
  el.querySelector('#st-hours').onchange = load;
  await load();
}

function statusViewer(inst, a) {
  const media = (m) => {
    const src = `/api/v1/instances/${inst.id}/messages/${encodeURIComponent(m.message_id)}/media`;
    if (m.type === 'image') return `<img src="${src}" alt="Status" style="max-width:100%;border-radius:12px;display:block">`;
    if (m.type === 'video') return `<video src="${src}" controls style="max-width:100%;border-radius:12px;display:block"></video>`;
    if (m.type === 'audio') return `<audio src="${src}" controls></audio>`;
    return '';
  };
  modal({
    title: a.name || (a.phone ? fmtPhone(a.phone) : 'Status'), eyebrow: `${a.count} status`, wide: true,
    body: a.items.map((m) => `<div style="margin-bottom:18px">${media(m)}
      ${m.body ? `<p style="font-size:13px;margin:10px 0 4px">${messageText(m)}</p>` : ''}
      <span class="small muted">${fmtDate(m.timestamp)}</span></div>`).join(''),
  });
}

// ================= Canais =================
async function tabChannels(el, inst) {
  el.innerHTML = `<div class="card"><div class="chat-layout">
    <div><div class="filters mb"><input class="input" id="cn-q" type="search" placeholder="Buscar canal" aria-label="Buscar canal" style="flex:1"></div>
      <div class="chat-list" id="cn-list"><div class="spinner"></div></div></div>
    <div id="cn-view"><div class="empty"><span class="obj o-chart"></span><h3>Selecione um canal</h3><p>O histórico do celular não traz posts de canais: use “Buscar posts recentes”.</p></div></div>
  </div></div>`;
  const r = await api('GET', `/instances/${inst.id}/channels`);
  const list = el.querySelector('#cn-list');
  let showOld = false;
  const followed = r.data.filter((c) => c.name);
  const others = r.data.filter((c) => !c.name);
  const render = () => {
    const q = el.querySelector('#cn-q').value.toLowerCase();
    const rows = (showOld ? [...followed, ...others] : followed).filter((c) => !q || (c.name || '').toLowerCase().includes(q));
    list.innerHTML = rows.map((c) => `<div class="chat-item" data-chat="${c.id}" tabindex="0">${avatarHTML(c.avatar_url, c.name || 'Canal', 40)}
      <span class="info"><b><span class="nm">${esc(c.name || 'Canal não seguido · ' + c.jid.split('@')[0].slice(-6))}</span>${c.muted ? chatStateIcons({ muted: true }) : ''}</b>
      <span>${c.posts ? esc(c.last_post_preview || '') : 'Nenhum post carregado'}</span></span>
      <span class="side">${c.last_post_at ? fmtAgo(c.last_post_at) : ''}<br><span class="tag">${fmtNum(c.posts)} posts</span></span></div>`).join('') ||
      '<p class="muted small" style="padding:10px">Nenhum canal seguido.</p>';
    if (others.length) {
      list.insertAdjacentHTML('beforeend', `<div class="load-more"><button class="btn ghost sm" id="cn-old">${showOld ? 'Ocultar' : 'Mostrar'} ${others.length} canais não seguidos</button></div>
        ${showOld ? '<p class="muted small" style="padding:0 10px 10px;line-height:1.6">Canais que você deixou de seguir ou que foram removidos. O WhatsApp não libera nome nem foto deles, só os posts públicos.</p>' : ''}`);
      list.querySelector('#cn-old').onclick = () => { showOld = !showOld; render(); };
    }
    list.querySelectorAll('[data-chat]').forEach((it) => {
      it.onclick = () => { list.querySelectorAll('.chat-item').forEach((x) => x.classList.toggle('active', x === it)); openChat(el.querySelector('#cn-view'), inst, +it.dataset.chat, { channel: true }); };
    });
  };
  el.querySelector('#cn-q').oninput = render;
  render();
}
