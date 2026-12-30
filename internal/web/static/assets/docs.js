import { esc, icon, jsonHTML, copy, toast } from './core.js';

let spec = null;

export async function docsPage({ page }) {
  if (!spec) spec = await (await fetch('/openapi.json')).json();
  const base = spec.servers[0].url;
  const ops = [];
  for (const [path, item] of Object.entries(spec.paths)) {
    for (const [method, op] of Object.entries(item)) ops.push({ path, method, ...op, id: op.operationId });
  }
  const byTag = spec.tags.map((t) => ({ ...t, ops: ops.filter((o) => o.tags[0] === t.name) }));

  page.innerHTML = `<div class="page-head"><div><span class="eyebrow">Referência da API · v${esc(spec.info.version)}</span><h1>Documentação</h1>
    <p>${ops.length} rotas. Abra uma rota para ver parâmetros, exemplo de resposta de cada status e testar ao vivo.</p></div>
    <div class="btns"><a class="btn sec" href="/openapi.json" target="_blank" rel="noopener">${icon('download', 14)}openapi.json</a><a class="btn" href="#/chaves">${icon('key', 14)}Gerar chave</a></div></div>
    <div class="docs">
      <nav class="docs-nav" aria-label="Rotas"><input class="input" id="dq" type="search" placeholder="Buscar rota…" aria-label="Buscar rota" style="margin-bottom:6px">
        <a href="javascript:void 0" data-go="intro">Começando</a><a href="javascript:void 0" data-go="webhooks">Webhooks e WebSocket</a>
        ${byTag.map((t) => `<div class="grp">${esc(t.name)}</div>${t.ops.map((o) => `<a href="javascript:void 0" data-go="${o.id}" data-s="${esc((o.path + ' ' + o.summary).toLowerCase())}"><span class="method m-${o.method}" style="display:inline-block;width:auto;padding:1px 5px;font-size:8px;margin-right:6px">${o.method.toUpperCase()}</span>${esc(o.summary)}</a>`).join('')}`).join('')}
      </nav>
      <div id="docs-main">
        <section class="card mb" id="intro"><div class="grid cols-2">
          <div><h2>Começando</h2><p class="sub" style="line-height:1.8;font-size:11px">${esc(spec.info.description)}</p>
            <div class="kv mt"><div>URL base</div><div class="mono small">${esc(base)}</div><div>Autenticação</div><div class="mono small">X-API-Key: wsk_…</div>
            <div>Formato</div><div>JSON (UTF-8)</div><div>Paginação</div><div>Cursor: envie <span class="mono">cursor=next_cursor</span></div><div>Erros</div><div class="mono small">{"error":{"code","message"}}</div></div></div>
          <div><h4 style="font-size:10px;font-weight:600;letter-spacing:1px;color:#A1A6B1;text-transform:uppercase;margin:0 0 10px">Primeira mensagem em 3 passos</h4>
            <pre class="code"><span class="b"># 1. crie e conecte (QR code)</span>
curl -X POST ${esc(base)}/instances -H "X-API-Key: $KEY" \\
  -H "Content-Type: application/json" -d '{"name":"Comercial"}'
curl -X POST ${esc(base)}/instances/1/connect -H "X-API-Key: $KEY" \\
  -d '{"method":"qr"}'

<span class="b"># 2. envie</span>
curl -X POST ${esc(base)}/instances/1/messages/text \\
  -H "X-API-Key: $KEY" -H "Content-Type: application/json" \\
  -d '{"to":"5541999999999","text":"Olá!"}'

<span class="b"># 3. liste as conversas dos últimos 180 dias</span>
curl ${esc(base)}/instances/1/chats -H "X-API-Key: $KEY"</pre></div></div></section>
        <section class="card mb" id="webhooks"><h2>Webhooks e WebSocket</h2><p class="sub">Configure a URL em Instâncias → Configurações. Cada POST traz o envelope abaixo e os headers <span class="mono">X-Wosch-Event</span> e <span class="mono">X-Wosch-Signature: sha256=HMAC(segredo, corpo)</span>. Falhas são reenviadas até 6 vezes (10s, 20s, 40s…).</p>
          <div class="grid cols-2 mt"><div class="table-wrap"><table class="params">${Object.entries(spec['x-webhook-events']).map(([k, v]) => `<tr><td>${esc(k)}</td><td class="small">${esc(v)}</td></tr>`).join('')}</table></div>
          <div><pre class="code">${jsonHTML({ instance_id: 1, event: 'messages.upsert', timestamp: '2026-11-25T14:31:08Z', data: [{ id: '3EB0C431D2A1F0B7E9A2', chat_jid: '123456789012345@lid', chat_alt: '5541988887777@s.whatsapp.net', sender_phone: '5541988887777', push_name: 'Carlos', from_me: false, is_group: false, timestamp: '2026-11-25T14:31:08Z', type: 'text', body: 'Pode me enviar o orçamento?' }] })}</pre>
          <p class="small muted" style="line-height:1.7">Tempo real sem webhook: <span class="mono">wss://…/api/v1/ws?token=SUA_CHAVE&instance_id=1&events=messages.upsert,qr</span></p>
          <pre class="code"><span class="b">// Node.js: validar a assinatura</span>
const crypto = require('crypto');
const esperado = 'sha256=' + crypto.createHmac('sha256', SEGREDO)
  .update(rawBody).digest('hex');
if (esperado !== req.headers['x-wosch-signature']) return res.sendStatus(401);</pre></div></div></section>
        ${byTag.map((t) => `<div class="section-title" id="tag-${esc(t.name)}"><div><h2>${esc(t.name)}<span class="pill-count">${t.ops.length}</span></h2><p>${esc(t.description)}</p></div></div>
          ${t.ops.map((o) => opHTML(o)).join('')}`).join('')}
      </div></div>`;

  page.querySelectorAll('[data-go]').forEach((a) => {
    a.onclick = () => {
      const el = document.getElementById(a.dataset.go);
      if (!el) return;
      if (el.classList.contains('op') && !el.classList.contains('open')) toggle(el, ops);
      el.scrollIntoView({ behavior: 'smooth', block: 'start' });
    };
  });
  document.getElementById('dq').oninput = (e) => {
    const q = e.target.value.toLowerCase();
    page.querySelectorAll('.docs-nav [data-s]').forEach((a) => { a.hidden = q && !a.dataset.s.includes(q); });
    page.querySelectorAll('.op').forEach((o) => { o.hidden = q && !o.dataset.s.includes(q); });
  };
  page.querySelectorAll('.op-head').forEach((h) => { h.onclick = () => toggle(h.closest('.op'), ops); });
}

function opHTML(o) {
  return `<div class="op" id="${o.id}" data-s="${esc((o.path + ' ' + o.summary).toLowerCase())}">
    <button class="op-head" aria-expanded="false"><span class="method m-${o.method}">${o.method.toUpperCase()}</span>
      <span class="path">${esc(o.path).replace(/\{(\w+)\}/g, '<span style="color:var(--cor)">{$1}</span>')}</span>
      <span class="sum">${esc(o.summary)}</span><span class="chev">${icon('right', 14, 2)}</span></button>
    <div class="op-body" hidden></div></div>`;
}

function toggle(el, ops) {
  const open = !el.classList.contains('open');
  el.classList.toggle('open', open);
  el.querySelector('.op-head').setAttribute('aria-expanded', open);
  const body = el.querySelector('.op-body');
  body.hidden = !open;
  if (open && !body.dataset.ready) {
    body.dataset.ready = '1';
    renderBody(body, ops.find((o) => o.id === el.id));
  }
}

function exampleOf(content) {
  if (!content) return null;
  const c = content['application/json'] || content['text/csv'];
  if (!c) return null;
  if (c.examples) return Object.values(c.examples);
  return [{ summary: '', value: c.example }];
}

function renderBody(body, o) {
  const base = spec.servers[0].url;
  const params = o.parameters || [];
  const reqEx = o.requestBody?.content?.['application/json']?.example;
  const responses = Object.entries(o.responses || {});
  const options = [];
  responses.forEach(([code, r]) => {
    const exs = exampleOf(r.content) || [{ summary: '', value: null }];
    exs.forEach((ex, i) => options.push({ code, label: `${code} · ${ex.summary || r.description}`, value: ex.value }));
  });
  body.innerHTML = `<div>
      ${o.description ? `<p class="desc">${esc(o.description)}</p>` : ''}
      <div class="btns mb">${o['x-scope'] ? `<span class="tag cor">permissão: ${esc(o['x-scope'])}</span>` : '<span class="tag">pública</span>'}<span class="tag mono">${esc(o.method.toUpperCase())} ${esc(base)}${esc(o.path)}</span></div>
      ${params.length ? `<h4>Parâmetros</h4><table class="params">${params.map((p) => `<tr><td>${esc(p.name)}${p.required ? ' <span class="req">obrigatório</span>' : ''}<br><span class="in">${esc(p.in)} · ${esc(p.schema?.type || 'string')}</span></td><td class="small">${esc(p.description || '')}${p.example !== undefined ? `<br><span class="muted">ex.: ${esc(p.example)}</span>` : ''}</td></tr>`).join('')}</table>` : ''}
      ${reqEx ? `<h4>Corpo da requisição</h4><pre class="code">${jsonHTML(reqEx)}</pre>` : ''}
      <div class="try"><h4>Testar agora</h4>
        ${params.filter((p) => p.in === 'path' || p.in === 'query').map((p) => `<div class="field" style="margin-bottom:8px"><label>${esc(p.name)} <span class="in muted">(${esc(p.in)})</span></label>
          <input class="input mono" data-p="${esc(p.name)}" data-in="${esc(p.in)}" value="${p.in === 'path' && p.example !== undefined ? esc(p.example) : ''}" placeholder="${p.example !== undefined ? esc(p.example) : ''}"></div>`).join('')}
        ${reqEx ? `<div class="field"><label>Corpo JSON</label><textarea class="input" data-body rows="7">${esc(JSON.stringify(reqEx, null, 2))}</textarea></div>` : ''}
        <div class="btns"><button class="btn sm" data-run>${icon('play', 12, 2)}Executar com minha sessão</button><span class="small muted">Usa o login do painel. Chamadas reais.</span></div>
        <div data-result hidden><div class="result-meta"></div><pre class="code"></pre></div></div>
    </div>
    <div>
      <div class="resp-head"><h4 style="margin:0">Resposta</h4><select data-resp aria-label="Status da resposta">${options.map((op, i) => `<option value="${i}">${esc(op.label)}</option>`).join('')}</select></div>
      <pre class="code" data-resp-code></pre>
      <h4 class="mt">Exemplo de chamada</h4>
      <div class="snippet-tabs">${['cURL', 'JavaScript', 'Python', 'PHP'].map((l, i) => `<button data-lang="${l}" class="${i === 0 ? 'active' : ''}">${l}</button>`).join('')}
        <button data-copy style="margin-left:auto">${icon('copy', 11)} Copiar</button></div>
      <pre class="code" data-snippet></pre>
    </div>`;
  const respSel = body.querySelector('[data-resp]');
  const showResp = () => {
    const op = options[+respSel.value];
    body.querySelector('[data-resp-code]').innerHTML = op?.value == null ? '<span class="b">sem corpo / binário</span>' : jsonHTML(op.value);
  };
  respSel.onchange = showResp; showResp();

  let lang = 'cURL';
  const buildURL = () => {
    let path = o.path;
    const q = new URLSearchParams();
    body.querySelectorAll('[data-p]').forEach((i) => {
      const v = i.value.trim();
      if (i.dataset.in === 'path') path = path.replace(`{${i.dataset.p}}`, encodeURIComponent(v || `{${i.dataset.p}}`));
      else if (v) q.set(i.dataset.p, v);
    });
    return path + (q.toString() ? '?' + q : '');
  };
  const curBody = () => body.querySelector('[data-body]')?.value;
  const snippet = () => {
    const url = base + buildURL();
    const b = curBody() ? JSON.stringify(JSON.parse(safe(curBody()))) : null;
    const M = o.method.toUpperCase();
    const s = {
      cURL: `curl -X ${M} "${url}" \\\n  -H "X-API-Key: SUA_CHAVE"${b ? ` \\\n  -H "Content-Type: application/json" \\\n  -d '${b}'` : ''}`,
      JavaScript: `const res = await fetch("${url}", {\n  method: "${M}",\n  headers: { "X-API-Key": "SUA_CHAVE"${b ? ', "Content-Type": "application/json"' : ''} },${b ? `\n  body: JSON.stringify(${JSON.stringify(JSON.parse(b), null, 2).replace(/\n/g, '\n  ')}),` : ''}\n});\nconst data = await res.json();`,
      Python: `import requests\n\nres = requests.${o.method}(\n    "${url}",\n    headers={"X-API-Key": "SUA_CHAVE"},${b ? `\n    json=${pyLiteral(JSON.parse(b))},` : ''}\n)\nprint(res.status_code, res.json())`,
      PHP: `$ch = curl_init("${url}");\ncurl_setopt_array($ch, [\n  CURLOPT_CUSTOMREQUEST => "${M}",\n  CURLOPT_RETURNTRANSFER => true,\n  CURLOPT_HTTPHEADER => ["X-API-Key: SUA_CHAVE"${b ? ', "Content-Type: application/json"' : ''}],${b ? `\n  CURLOPT_POSTFIELDS => '${b}',` : ''}\n]);\n$data = json_decode(curl_exec($ch), true);`,
    }[lang];
    body.querySelector('[data-snippet]').textContent = s;
    return s;
  };
  body.querySelectorAll('[data-lang]').forEach((bt) => {
    bt.onclick = () => { lang = bt.dataset.lang; body.querySelectorAll('[data-lang]').forEach((x) => x.classList.toggle('active', x === bt)); snippet(); };
  });
  body.querySelector('[data-copy]').onclick = () => copy(snippet());
  body.querySelectorAll('[data-p],[data-body]').forEach((i) => { i.oninput = snippet; });
  snippet();

  body.querySelector('[data-run]').onclick = async () => {
    const path = buildURL();
    if (/\{\w+\}/.test(path)) { toast('Preencha os parâmetros de caminho', 'err'); return; }
    if (/DELETE/i.test(o.method) && !confirm('Esta chamada é real e pode apagar dados. Continuar?')) return;
    const opts = { method: o.method.toUpperCase(), credentials: 'same-origin', headers: {} };
    if (curBody()) {
      try { JSON.parse(curBody()); } catch { toast('JSON inválido', 'err'); return; }
      opts.body = curBody(); opts.headers['Content-Type'] = 'application/json';
    }
    const out = body.querySelector('[data-result]');
    out.hidden = false;
    out.querySelector('pre').textContent = 'Executando…';
    const t0 = performance.now();
    try {
      const res = await fetch('/api/v1' + path, opts);
      const ms = Math.round(performance.now() - t0);
      const ct = res.headers.get('content-type') || '';
      const text = await res.text();
      out.querySelector('.result-meta').innerHTML = `<span class="badge b-${res.ok ? 'ok' : res.status >= 500 ? 'err' : 'warn'}"><i></i>HTTP ${res.status}</span><span>${ms} ms</span><span class="mono">${esc(ct.split(';')[0])}</span>`;
      out.querySelector('pre').innerHTML = ct.includes('json') ? jsonHTML(JSON.parse(text || 'null')) : esc(text.slice(0, 5000));
    } catch (e) { out.querySelector('pre').textContent = String(e); }
  };
}

function safe(s) { try { JSON.parse(s); return s; } catch { return 'null'; } }
function pyLiteral(v, ind = '    ') {
  return JSON.stringify(v, null, 4).replace(/\btrue\b/g, 'True').replace(/\bfalse\b/g, 'False').replace(/\bnull\b/g, 'None').replace(/\n/g, '\n' + ind);
}
