import { state, api, esc, icon, modal, toast, toastErr, confirmDialog, badge, httpBadge, fmtDate, fmtAgo, fmtNum, copy, jsonHTML, pager, initials } from './core.js';

const SCOPE_INFO = {
  '*': 'Acesso total',
  'instances:read': 'Ver instâncias e status', 'instances:write': 'Criar, conectar e configurar instâncias',
  'messages:read': 'Ler conversas e mensagens', 'messages:write': 'Marcar lidas e pedir histórico', 'messages:send': 'Enviar mensagens',
  'contacts:read': 'Ler e exportar contatos', 'groups:read': 'Ver grupos', 'groups:write': 'Gerenciar grupos',
  'logs:read': 'Ver logs', 'keys:write': 'Gerar e revogar chaves',
};

// ================= chaves =================
export async function keysPage({ page }) {
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Acesso à API</span><h1>Chaves de API</h1>
    <p>Cada chave registra quem a gerou, quando foi usada pela última vez e de qual IP.</p></div>
    <button class="btn" id="k-new"><span class="plus">+</span>Gerar chave</button></div>
    <div class="card"><div class="table-wrap"><table class="t"><thead><tr><th>Chave</th><th>Permissões</th><th>Instâncias</th><th>Gerada por</th><th>Último uso</th><th>Req. 24h</th><th>Status</th><th></th></tr></thead>
    <tbody id="k-body"><tr><td colspan="8"><div class="spinner"></div></td></tr></tbody></table></div></div>
    <div class="alert info mt"><span>Use no header <code class="mono">X-API-Key: wsk_...</code> ou <code class="mono">Authorization: Bearer wsk_...</code>. Veja exemplos na <a href="#/docs">documentação</a>.</span></div>`;
  const [res, inst] = await Promise.all([api('GET', '/api-keys'), api('GET', '/instances').catch(() => ({ data: [] }))]);
  const instName = Object.fromEntries((inst.data || []).map((i) => [i.id, i.name]));
  const body = document.getElementById('k-body');
  body.innerHTML = res.data.map((k) => {
    const st = k.revoked_at ? badge('err', 'Revogada') : k.expires_at && new Date(k.expires_at) < new Date() ? badge('warn', 'Expirada') : badge('ok', 'Ativa');
    return `<tr><td><b>${esc(k.name)}</b><small class="mono">${esc(k.prefix)}••••••••</small></td>
      <td>${k.scopes.map((s) => `<span class="tag ${s === '*' ? 'cor' : ''}" title="${esc(SCOPE_INFO[s] || '')}">${esc(s)}</span>`).join('')}</td>
      <td>${k.instance_ids?.length ? k.instance_ids.map((i) => `<span class="tag">${esc(instName[i] || '#' + i)}</span>`).join('') : '<span class="muted small">Todas</span>'}</td>
      <td><span style="display:flex;align-items:center;gap:8px"><span class="avatar" style="width:24px;height:24px">${esc(initials(k.created_by_name))}</span>
        <span><b>${esc(k.created_by_name)}</b><small>${esc(k.created_by_email)} · ${fmtDate(k.created_at, false)}</small></span></span></td>
      <td>${fmtAgo(k.last_used_at)}${k.last_used_ip ? `<small class="mono">${esc(k.last_used_ip)}</small>` : ''}</td>
      <td>${fmtNum(k.requests_24h)}</td>
      <td>${st}${k.revoked_at ? `<small>por ${esc(k.revoked_by_name || '—')} · ${fmtDate(k.revoked_at, false)}</small>` : k.expires_at ? `<small>expira ${fmtDate(k.expires_at, false)}</small>` : ''}</td>
      <td class="right nowrap">${k.revoked_at ? '' : `<a class="btn ghost sm" href="#/logs/api?api_key_id=${k.id}">Logs</a><button class="btn ghost sm" style="color:var(--danger)" data-revoke="${k.id}" data-name="${esc(k.name)}">Revogar</button>`}</td></tr>`;
  }).join('') || '<tr><td colspan="8"><div class="empty"><span class="obj o-gear"></span><h3>Nenhuma chave ainda</h3><p>Gere uma chave para seu sistema enviar e ler mensagens.</p></div></td></tr>';
  body.querySelectorAll('[data-revoke]').forEach((b) => {
    b.onclick = async () => {
      if (!(await confirmDialog({ title: 'Revogar chave', text: `A chave <b>${esc(b.dataset.name)}</b> para de funcionar imediatamente. Integrações que a usam vão receber 401.`, confirm: 'Revogar', danger: true }))) return;
      try { await api('DELETE', `/api-keys/${b.dataset.revoke}`); toast('Chave revogada'); keysPage({ page }); } catch (e) { toastErr(e); }
    };
  });
  document.getElementById('k-new').onclick = () => {
    const scopes = res.available_scopes;
    const m = modal({
      title: 'Gerar chave de API', eyebrow: `Gerada por ${state.user.name}`, wide: true,
      body: `<div class="form-grid"><div class="field"><label for="kn-name">Nome da integração</label><input class="input" id="kn-name" placeholder="Ex.: CRM, n8n, Site"></div>
        <div class="field"><label for="kn-exp">Validade</label><select class="input" id="kn-exp"><option value="0">Sem expiração</option><option value="30">30 dias</option><option value="90">90 dias</option><option value="365">1 ano</option></select></div></div>
        <span class="lbl">Permissões</span><div class="checks" style="margin:8px 0 16px">${scopes.map((s) => `<label class="check" title="${esc(SCOPE_INFO[s] || '')}"><input type="checkbox" value="${s}" ${s === '*' ? 'checked' : ''}>${esc(s)}<span class="muted" style="font-size:9px">${esc(SCOPE_INFO[s] || '')}</span></label>`).join('')}</div>
        <span class="lbl">Instâncias permitidas</span><div class="checks" id="kn-inst" style="margin-top:8px">${(inst.data || []).map((i) => `<label class="check"><input type="checkbox" value="${i.id}">${esc(i.name)}</label>`).join('') || '<span class="muted small">Nenhuma instância criada.</span>'}</div>
        <small class="muted" style="display:block;margin-top:8px;font-size:9px">Nenhuma marcada = acesso a todas.</small>`,
      foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn" id="kn-go">${icon('key', 14)}Gerar chave</button>`,
    });
    m.el.querySelector('#kn-go').onclick = async () => {
      const name = m.el.querySelector('#kn-name').value.trim();
      if (!name) { toast('Dê um nome para a chave', 'err'); return; }
      const sc = [...m.el.querySelectorAll('.checks:not(#kn-inst) input:checked')].map((i) => i.value);
      const ids = [...m.el.querySelectorAll('#kn-inst input:checked')].map((i) => +i.value);
      try {
        const k = await api('POST', '/api-keys', { name, scopes: sc.includes('*') ? ['*'] : sc, instance_ids: ids, expires_in_days: +m.el.querySelector('#kn-exp').value });
        m.close();
        const r = modal({
          title: 'Chave gerada', eyebrow: k.name,
          body: `<div class="alert warn mb"><span><b>Copie agora.</b> Por segurança esta chave não será exibida de novo.</span></div>
            <div class="key-box"><code class="mono">${esc(k.key)}</code><button class="icon-btn" id="kc" aria-label="Copiar chave">${icon('copy', 14)}</button></div>
            <pre class="code mt">curl ${esc(location.origin)}/api/v1/instances \\\n  -H "X-API-Key: ${esc(k.key)}"</pre>`,
          foot: `<button class="btn" data-close>Já copiei</button>`, onClose: () => keysPage({ page }),
        });
        r.el.querySelector('#kc').onclick = () => copy(k.key);
      } catch (e) { toastErr(e); }
    };
  };
}

// ================= usuários =================
export async function usersPage({ page }) {
  const roles = { admin: 'Admin', operator: 'Operador', viewer: 'Leitura' };
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Equipe</span><h1>Usuários</h1><p>Quem acessa o painel. Admin gerencia usuários e vê a auditoria.</p></div>
    <button class="btn" id="u-new"><span class="plus">+</span>Novo usuário</button></div>
    <div class="card"><div class="table-wrap"><table class="t"><thead><tr><th>Usuário</th><th>Perfil</th><th>Chaves ativas</th><th>Último acesso</th><th>Status</th><th></th></tr></thead><tbody id="u-body"></tbody></table></div></div>`;
  const r = await api('GET', '/users');
  document.getElementById('u-body').innerHTML = r.data.map((u) => `<tr><td><span style="display:flex;align-items:center;gap:10px"><span class="avatar">${esc(initials(u.name))}</span><span><b>${esc(u.name)}</b><small>${esc(u.email)}</small></span></span></td>
    <td><select class="input" data-role="${u.id}" style="width:auto;padding:6px 9px;font-size:11px" aria-label="Perfil">${Object.entries(roles).map(([k, l]) => `<option value="${k}" ${k === u.role ? 'selected' : ''}>${l}</option>`).join('')}</select></td>
    <td>${fmtNum(u.api_keys)}</td><td>${fmtAgo(u.last_login_at)}</td><td>${u.active ? badge('ok', 'Ativo') : badge('off', 'Desativado')}</td>
    <td class="right nowrap"><button class="btn ghost sm" data-pass="${u.id}">Trocar senha</button><button class="btn ghost sm" data-toggle="${u.id}" data-active="${u.active}">${u.active ? 'Desativar' : 'Reativar'}</button></td></tr>`).join('');
  const patch = async (id, body, msg) => { try { await api('PATCH', `/users/${id}`, body); toast(msg); usersPage({ page }); } catch (e) { toastErr(e); } };
  page.querySelectorAll('[data-role]').forEach((s) => { s.onchange = () => patch(s.dataset.role, { role: s.value }, 'Perfil alterado'); });
  page.querySelectorAll('[data-toggle]').forEach((b) => { b.onclick = () => patch(b.dataset.toggle, { active: b.dataset.active !== 'true' }, 'Usuário atualizado'); });
  page.querySelectorAll('[data-pass]').forEach((b) => {
    b.onclick = () => {
      const m = modal({ title: 'Trocar senha', body: `<div class="field"><label for="np">Nova senha (8+ caracteres)</label><input class="input" id="np" type="password" autocomplete="new-password"></div>`,
        foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn" id="np-go">Salvar</button>` });
      m.el.querySelector('#np-go').onclick = () => { m.close(); patch(b.dataset.pass, { password: m.el.querySelector('#np').value }, 'Senha alterada'); };
    };
  });
  document.getElementById('u-new').onclick = () => {
    const m = modal({
      title: 'Novo usuário', body: `<div class="field"><label for="nu-n">Nome</label><input class="input" id="nu-n"></div>
        <div class="field"><label for="nu-e">E-mail</label><input class="input" id="nu-e" type="email"></div>
        <div class="field"><label for="nu-p">Senha inicial (8+ caracteres)</label><input class="input" id="nu-p" type="password" autocomplete="new-password"></div>
        <div class="field"><label for="nu-r">Perfil</label><select class="input" id="nu-r"><option value="operator">Operador: tudo menos usuários e auditoria</option><option value="viewer">Leitura: só visualiza</option><option value="admin">Admin: acesso total</option></select></div>`,
      foot: `<button class="btn sec" data-close>Cancelar</button><button class="btn" id="nu-go">Criar usuário</button>`,
    });
    m.el.querySelector('#nu-go').onclick = async () => {
      try {
        await api('POST', '/users', { name: m.el.querySelector('#nu-n').value, email: m.el.querySelector('#nu-e').value, password: m.el.querySelector('#nu-p').value, role: m.el.querySelector('#nu-r').value });
        m.close(); toast('Usuário criado'); usersPage({ page });
      } catch (e) { toastErr(e); }
    };
  };
}

// ================= logs =================
export async function logsPage({ page, params }, tab) {
  const tabs = [['api', 'Requisições'], ['eventos', 'Eventos'], ['webhooks', 'Webhooks'], ...(state.user.role === 'admin' ? [['auditoria', 'Auditoria']] : [])];
  const inst = await api('GET', '/instances').catch(() => ({ data: [] }));
  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Rastreabilidade</span><h1>Logs</h1><p>Toda requisição, evento de conexão, entrega de webhook e ação administrativa.</p></div></div>
    <div class="filters mb"><div class="tabs" id="lg-tabs">${tabs.map(([k, l]) => `<button data-t="${k}" class="${k === tab ? 'active' : ''}">${l}</button>`).join('')}</div>
      <span style="margin-left:auto"></span>
      ${tab !== 'auditoria' ? `<select class="input" id="lg-inst" aria-label="Instância"><option value="">Todas as instâncias</option>${(inst.data || []).map((i) => `<option value="${i.id}">${esc(i.name)}</option>`).join('')}</select>` : ''}
      ${tab === 'api' ? `<select class="input" id="lg-st" aria-label="Status"><option value="">Todos os status</option><option value="2xx">2xx sucesso</option><option value="4xx">4xx cliente</option><option value="5xx">5xx servidor</option><option value="error">Só erros</option></select>
        <select class="input" id="lg-m" aria-label="Método"><option value="">Todos os métodos</option><option>GET</option><option>POST</option><option>PATCH</option><option>DELETE</option></select>` : ''}
      ${tab === 'eventos' ? `<select class="input" id="lg-lvl" aria-label="Nível"><option value="">Todos os níveis</option><option value="info">Info</option><option value="warn">Aviso</option><option value="error">Erro</option></select>` : ''}
      ${tab === 'webhooks' ? `<select class="input" id="lg-st" aria-label="Status"><option value="">Todas</option><option value="error">Só falhas</option></select>` : ''}
      <button class="btn sec sm" id="lg-ref">${icon('refresh', 13)}Atualizar</button></div>
    ${params.get('api_key_id') ? `<div class="alert info mb"><span>Filtrando pela chave #${esc(params.get('api_key_id'))}. <a href="#/logs/api">Limpar filtro</a></span></div>` : ''}
    <div class="card"><div class="table-wrap"><table class="t"><thead id="lg-head"></thead><tbody id="lg-body"></tbody></table></div>
    <div class="load-more"><button class="btn ghost" data-more hidden>Carregar mais</button></div></div>`;
  document.getElementById('lg-tabs').onclick = (e) => { const b = e.target.closest('[data-t]'); if (b) location.hash = `#/logs/${b.dataset.t}`; };
  const head = document.getElementById('lg-head'), body = document.getElementById('lg-body');
  const v = (id) => document.getElementById(id)?.value || '';
  const cfg = {
    api: {
      head: ['Quando', 'Requisição', 'Status', 'Tempo', 'Quem', 'Instância', 'IP'],
      url: (c) => `/logs/api?limit=50${v('lg-inst') ? '&instance_id=' + v('lg-inst') : ''}${v('lg-st') ? '&status=' + v('lg-st') : ''}${v('lg-m') ? '&method=' + v('lg-m') : ''}${params.get('api_key_id') ? '&api_key_id=' + params.get('api_key_id') : ''}${c ? '&cursor=' + c : ''}`,
      row: (l) => [`<span class="nowrap small">${fmtDate(l.created_at)}</span>`, `<span class="method m-${l.method.toLowerCase()}" style="display:inline-block;width:auto;padding:3px 7px;margin-right:8px">${l.method}</span><span class="mono small">${esc(l.path)}</span>`,
        httpBadge(l.status), `<span class="${l.latency_ms > 1000 ? '' : 'muted'} small">${fmtNum(l.latency_ms)} ms</span>`,
        l.api_key_name ? `<b>${esc(l.api_key_name)}</b><small class="mono">${esc(l.api_key_prefix)}… · ${esc(l.user_name || '')}</small>` : `<b>${esc(l.user_name || '—')}</b><small>painel</small>`,
        l.instance_id ? `#${l.instance_id}` : '—', `<span class="mono small">${esc(l.ip || '')}</span>`],
      detail: (l) => ({ rota: l.route, path: l.path, requisicao: tryJSON(l.request), erro: tryJSON(l.error) }),
    },
    eventos: {
      head: ['Quando', 'Instância', 'Nível', 'Tipo', 'Mensagem'],
      url: (c) => `/logs/events?limit=50${v('lg-inst') ? '&instance_id=' + v('lg-inst') : ''}${v('lg-lvl') ? '&level=' + v('lg-lvl') : ''}${c ? '&cursor=' + c : ''}`,
      row: (e) => [`<span class="nowrap small">${fmtDate(e.created_at)}</span>`, esc(e.instance_name || 'Sistema'), badge({ info: 'info', warn: 'warn', error: 'err' }[e.level] || 'off', e.level), `<span class="tag">${esc(e.type)}</span>`, esc(e.message)],
      detail: (e) => e.data,
    },
    webhooks: {
      head: ['Quando', 'Instância', 'Evento', 'URL', 'Resposta', 'Tentativa', 'Tempo'],
      url: (c) => `/logs/webhooks?limit=50${v('lg-inst') ? '&instance_id=' + v('lg-inst') : ''}${v('lg-st') ? '&status=' + v('lg-st') : ''}${c ? '&cursor=' + c : ''}`,
      row: (w) => [`<span class="nowrap small">${fmtDate(w.created_at)}</span>`, `#${w.instance_id}`, `<span class="tag">${esc(w.event)}</span>`, `<span class="mono small">${esc(w.url)}</span>`,
        w.status_code ? httpBadge(w.status_code) : badge('err', 'falhou'), `${w.attempt}ª`, `<span class="small muted">${w.latency_ms ?? '—'} ms</span>`],
      detail: (w) => (w.error ? { erro: w.error } : null),
    },
    auditoria: {
      head: ['Quando', 'Quem', 'Ação', 'Alvo', 'IP'],
      url: (c) => `/logs/audit?limit=50${c ? '&cursor=' + c : ''}`,
      row: (a) => [`<span class="nowrap small">${fmtDate(a.created_at)}</span>`, `<b>${esc(a.user_name || '—')}</b>${a.api_key_name ? `<small>via chave ${esc(a.api_key_name)}</small>` : ''}`,
        `<span class="tag cor">${esc(a.action)}</span>`, `<span class="mono small">${esc(a.target || '—')}</span>`, `<span class="mono small">${esc(a.ip || '')}</span>`],
      detail: (a) => a.data,
    },
  }[tab];
  head.innerHTML = `<tr>${cfg.head.map((h) => `<th>${h}</th>`).join('')}</tr>`;
  let rowsData = [];
  const pg = pager(page, (c) => api('GET', cfg.url(c)), (rows, reset) => {
    if (reset) { body.innerHTML = ''; rowsData = []; }
    if (reset && !rows.length) body.innerHTML = `<tr><td colspan="${cfg.head.length}" class="muted">Nenhum registro.</td></tr>`;
    rows.forEach((r) => {
      const idx = rowsData.push(r) - 1;
      body.insertAdjacentHTML('beforeend', `<tr class="click" data-i="${idx}">${cfg.row(r).map((c) => `<td>${c}</td>`).join('')}</tr>`);
    });
  });
  body.onclick = (e) => {
    const tr = e.target.closest('tr.click');
    if (!tr) return;
    const next = tr.nextElementSibling;
    if (next?.classList.contains('detail-row')) { next.remove(); return; }
    const d = cfg.detail(rowsData[+tr.dataset.i]);
    tr.insertAdjacentHTML('afterend', `<tr class="detail-row"><td colspan="${cfg.head.length}"><pre class="code">${d ? jsonHTML(clean(d)) : 'Sem detalhes.'}</pre></td></tr>`);
  };
  ['lg-inst', 'lg-st', 'lg-m', 'lg-lvl'].forEach((id) => document.getElementById(id)?.addEventListener('change', pg.reload));
  document.getElementById('lg-ref').onclick = pg.reload;
  await pg.reload();
}

function tryJSON(s) { if (!s) return null; try { return JSON.parse(s); } catch { return s; } }
function clean(o) { if (o && typeof o === 'object' && !Array.isArray(o)) { return Object.fromEntries(Object.entries(o).filter(([, v]) => v !== null && v !== undefined)); } return o; }
