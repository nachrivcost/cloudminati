(() => {
  const C = { vm: ['Máquina virtual', 's1'], db: ['Base de datos', 's5'], lb: ['Balanceador', 's6'], k8s: ['Cluster Kubernetes', 's7'], fn: ['Función', 's3'], cdn: ['CDN', 's8'], run: ['Cloud Run', 's3'] };
  const R = [
    ['bastion-temp-02', 'Northwind Logistics', 'Payments', 'payments-prod', 'vm', '12 min', { ip: '203.0.113.92', priv: '10.40.3.17' }],
    ['orders-db', 'Northwind Logistics', 'Payments', 'payments-prod', 'db', '12 min', { pg: '14.12', priv: '10.40.8.4' }],
    ['checkout-alb', 'Northwind Logistics', 'Payments', 'payments-prod', 'lb', '12 min', { fqdn: 'checkout.payments.example.com', priv: '10.40.1.22' }],
    ['api-edge', 'Northwind Logistics', 'Payments', 'payments-stg', 'cdn', '40 min', { fqdn: 'api.payments.example.com' }],
    ['invoices-fn', 'Northwind Logistics', 'Payments', 'payments-prod', 'fn', '12 min', { priv: '10.40.12.9' }],
    ['loyalty-pg', 'Acme Retail', 'Loyalty', 'acme-loyalty-pro', 'db', '31 min', { pg: '13.16' }],
    ['legacy-shop-01', 'Acme Retail', 'Website', 'acme-web-prod', 'vm', '31 min', { php: '7.4.33', priv: '10.40.21.9' }],
    ['legacy-shop-02', 'Acme Retail', 'Website', 'acme-web-prod', 'vm', '31 min', { php: '7.4.33', priv: '10.40.21.10' }],
    ['status-page', 'Acme Retail', 'Website', 'acme-web-prod', 'run', '31 min', { fqdn: 'status.payments.example.com' }],
    ['reports', 'Helios Energy', 'Data platform', 'helios-data-prd', 'db', '8 min', { pg: '12.22' }],
    ['batch-gke', 'Helios Energy', 'Data platform', 'helios-data-prd', 'k8s', '8 min', { k8s: '1.30.9', priv: '10.40.64.2' }],
    ['ml-gke', 'Helios Energy', 'Research', 'helios-ml-dev', 'k8s', '19 min', { k8s: '1.30.5' }],
    ['policy-db', 'Quanta Insurance', 'Policies', 'quanta-prod', 'db', '22 min', { pg: '13.18', priv: '10.40.33.5' }],
    ['quotes-api', 'Quanta Insurance', 'Policies', 'quanta-prod', 'vm', '22 min', { priv: '10.40.33.18' }],
    ['claims-eks', 'Quanta Insurance', 'Claims', 'quanta-claims', 'k8s', '27 min', { k8s: '1.30', priv: '10.40.34.10' }],
    ['cms-worker', 'Vela Health', 'Patient portal', 'vela-web', 'vm', '15 min', { php: '7.4.30', priv: '10.52.0.8' }],
    ['transcoder-03', 'Orion Media', 'Streaming', 'orion-prod', 'vm', '34 min', { priv: '10.40.72.3' }],
    ['assets-db', 'Orion Media', 'Streaming', 'orion-prod', 'db', '34 min', { pg: '14.15' }],
    ['ledger-pg', 'Kestrel Bank', 'Core banking', 'kestrel-core', 'db', '6 min', { pg: '14.17', priv: '10.40.90.7' }],
    ['statements-fn', 'Kestrel Bank', 'Core banking', 'kestrel-core', 'fn', '6 min', { priv: '10.40.91.2' }],
    ['intranet-01', 'Kestrel Bank', 'Intranet', 'kestrel-corp', 'vm', '18 min', { php: '7.4.33' }],
    ['booking-alb', 'Lumen Travel', 'Booking', 'lumen-booking', 'lb', '29 min', { priv: '10.40.110.6' }],
    ['match-gke', 'Nimbus Games', 'Matchmaking', 'nimbus-live', 'k8s', '11 min', { k8s: '1.30.7', priv: '10.40.128.2' }],
    ['runner-07', 'Cobalt Labs', 'CI', 'cobalt-ci', 'vm', '37 min', { priv: '10.40.200.41' }],
  ];
  const ES = document.documentElement.lang === 'es';
  const L = ES
    ? { none: 'Nada del inventario de demo coincide. Prueba uno de los ejemplos.', zero: '0 resultados', res: (n, c) => `${n} resultado${n > 1 ? 's' : ''} en ${c} cliente${c > 1 ? 's' : ''} · inventario de demo`, ago: (x) => `hace ${x}`, copied: 'Copiado', manual: 'Selecciona y copia', types: { vm: 'Máquina virtual', db: 'Base de datos', lb: 'Balanceador', k8s: 'Cluster Kubernetes', fn: 'Función', cdn: 'CDN', run: 'Cloud Run' }, first: (k) => ` · primeros ${k}`, agent: 'agente', n: (k) => `${k} resultado${k > 1 ? 's' : ''}` }
    : { none: 'Nothing in the demo inventory matches. Try one of the examples.', zero: '0 results', res: (n, c) => `${n} result${n > 1 ? 's' : ''} in ${c} client${c > 1 ? 's' : ''} · demo inventory`, ago: (x) => `${x} ago`, copied: 'Copied', manual: 'Select and copy', types: { vm: 'Virtual machine', db: 'Database', lb: 'Load balancer', k8s: 'Kubernetes cluster', fn: 'Function', cdn: 'CDN', run: 'Cloud Run' }, first: (k) => ` · first ${k} shown`, agent: 'agent', n: (k) => `${k} result${k > 1 ? 's' : ''}` };
  const WHY_EN = {
    '203.0.113.92': 'IP from an abuse report: client, account, machine and author.',
    '10.40.0.0/16': 'Resources with an address in the range, across every client.',
    '*.payments.example.com': 'DNS names on load balancers, CDNs and Cloud Run services.',
    'postgresql < 15': 'Databases on versions approaching end of support.',
    'kubernetes 1.30': 'EKS and GKE clusters on a given version.',
    'php 7.4': 'Machines and images with an unsupported runtime (requires the agent).',
  };
  const WHY_ES = {
    '203.0.113.92': 'IP de un aviso de abuso: cliente, cuenta, máquina y autor.',
    '10.40.0.0/16': 'Recursos con una dirección en el rango, en todos los clientes.',
    '*.payments.example.com': 'Nombres DNS en balanceadores, CDN y servicios de Cloud Run.',
    'postgresql < 15': 'Bases de datos en versiones próximas al fin de soporte.',
    'kubernetes 1.30': 'Clusters EKS y GKE en una versión concreta.',
    'php 7.4': 'Máquinas e imágenes con un runtime sin soporte (requiere el agente).',
  };
  const WHY = ES ? WHY_ES : WHY_EN;
  function hit(r, s) {
    const a = r[6]; s = s.trim().toLowerCase(); let m;
    if (!s) return null;
    if ((m = s.match(/^postgres(?:ql)?\s*<\s*(\d+)$/))) return a.pg && parseInt(a.pg) < +m[1] ? 'PostgreSQL ' + a.pg : null;
    if ((m = s.match(/^kubernetes\s+([\d.]+)$/))) return a.k8s && (a.k8s + '.').startsWith(m[1] + '.') ? 'Kubernetes ' + a.k8s : null;
    if ((m = s.match(/^php\s+([\d.]+)$/))) return a.php && a.php.startsWith(m[1]) ? 'php ' + a.php + ' · ' + L.agent : null;
    if ((m = s.match(/^(\d+\.\d+)\.0\.0\/16$/))) { const ip = [a.ip, a.priv].find((x) => x && x.startsWith(m[1] + '.')); return ip || null; }
    if (s.startsWith('*.')) return a.fqdn && a.fqdn.endsWith(s.slice(1)) ? a.fqdn : null;
    const f = [a.ip, a.priv, a.fqdn].find((x) => x && x.includes(s));
    if (f) return f;
    return [r[0], r[1], r[3]].some((x) => x.toLowerCase().includes(s)) ? r[0] : null;
  }
  window.cmGCP = ['helios-data-prd', 'helios-ml-dev', 'nimbus-live'];
  window.cmSearch = (s) => R.map((r) => [r, hit(r, s)]).filter((x) => x[1]);
  const q = document.getElementById('lq'), rows = document.getElementById('lrows');
  if (q && rows) {
    const why = document.getElementById('lwhy'), count = document.getElementById('lcount');
    const btns = [...document.querySelectorAll('.tryline button')];

  const map = document.getElementById('lmap');
  const paint = (() => {
    if (!map) return () => {};
    const CL = [['Northwind Logistics', 22], ['Acme Retail', 31], ['Helios Energy', 18], ['Boreal Foods', 12], ['Quanta Insurance', 27], ['Vela Health', 9], ['Orion Media', 16], ['Kestrel Bank', 34], ['Lumen Travel', 14], ['Atlas Mining', 11], ['Nimbus Games', 20], ['Tierra Agro', 8], ['Cobalt Labs', 15], ['Marea Ports', 10]];
    const accounts = (c) => [...new Set(R.filter((r) => r[1] === c).map((r) => r[3]))];
    let seed = 11; const rnd = () => ((seed = (seed * 16807) % 2147483647) / 2147483647);
    map.innerHTML = CL.map(([name, n], c) => {
      const own = accounts(name);
      let g = '';
      for (let i = 0; i < n; i++) { const nm = own[(i - 2 - c % 4) / 7]; const rg = rnd() < .22, gcp = nm ? window.cmGCP.includes(nm) : rg; g += `<i class="${gcp ? 'gcp' : 'aws'}"${nm ? ` data-a="${nm}"` : ''}></i>`; }
      return `<div class="lm-c" data-c="${name}"><p class="lm-n">${name}</p><div class="lm-g">${g}</div><p class="lm-k"></p></div>`;
    }).join('');
    const cells = [...map.querySelectorAll('i[data-a]')], cols = [...map.querySelectorAll('.lm-c')];
    const rowsOf = (a) => [...rows.querySelectorAll(`tr[data-a="${a}"]`)];
    map.addEventListener('mouseover', (e) => { const a = e.target.dataset && e.target.dataset.a; rows.querySelectorAll('tr.focus').forEach((t) => t.classList.remove('focus')); if (a) rowsOf(a).forEach((t) => t.classList.add('focus')); });
    map.addEventListener('mouseleave', () => rows.querySelectorAll('tr.focus').forEach((t) => t.classList.remove('focus')));
    rows.addEventListener('mouseover', (e) => { const tr = e.target.closest('tr[data-a]'); cells.forEach((c) => c.classList.toggle('focus', !!tr && c.dataset.a === tr.dataset.a)); });
    rows.addEventListener('mouseleave', () => cells.forEach((c) => c.classList.remove('focus')));
    return (hits) => {
      map.classList.toggle('q', hits.length > 0);
      const per = {};
      hits.forEach(([r]) => { per[r[3]] = (per[r[3]] || 0) + 1; });
      cells.forEach((c) => c.classList.toggle('hit', !!per[c.dataset.a]));
      cols.forEach((col) => {
        const k = hits.filter(([r]) => r[1] === col.dataset.c).length;
        col.classList.toggle('has', k > 0);
        col.querySelector('.lm-k').textContent = k ? L.n(k) : '';
      });
    };
  })();
    const esc = (s) => s.replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' }[c]));
    const MAX = 7;
    const render = () => {
      const s = q.value, hits = window.cmSearch(s);
      btns.forEach((b) => b.setAttribute('aria-pressed', String(b.dataset.q === s)));
      why.textContent = WHY[s] || '';
      paint(hits);
      if (!hits.length) { rows.innerHTML = `<tr><td colspan="4" class="empty">${L.none}</td></tr>`; count.textContent = L.zero; return; }
      rows.innerHTML = hits.slice(0, MAX).map(([r, h]) => `<tr data-a="${esc(r[3])}"><td><span class="lk">${esc(r[0])}</span><div class="sub"><i class="sw" style="--c:var(--${C[r[4]][1]})"></i>${L.types[r[4]]}</div></td><td>${esc(r[1])}<div class="sub">${esc(r[2])} › ${esc(r[3])}</div></td><td class="m">${esc(h)}</td><td class="sub">${L.ago(r[5])}</td></tr>`).join('');
      const n = new Set(hits.map(([r]) => r[1])).size;
      count.textContent = L.res(hits.length, n) + (hits.length > MAX ? L.first(MAX) : '');
    };
    q.addEventListener('input', render);
    btns.forEach((b) => b.addEventListener('click', () => { q.value = b.dataset.q; render(); }));
    render();
  }
  const tabs = [...document.querySelectorAll('.code-tabs [role=tab]')];
  const pick = (t) => tabs.forEach((o) => { const on = o === t; o.setAttribute('aria-selected', String(on)); o.tabIndex = on ? 0 : -1; document.getElementById(o.getAttribute('aria-controls')).hidden = !on; });
  tabs.forEach((t, k) => {
    t.addEventListener('click', () => pick(t));
    t.addEventListener('keydown', (e) => { if (e.key !== 'ArrowRight' && e.key !== 'ArrowLeft') return; const n = tabs[(k + (e.key === 'ArrowRight' ? 1 : tabs.length - 1)) % tabs.length]; pick(n); n.focus(); });
  });
  const copy = document.querySelector('.code-tabs .copy');
  if (copy) copy.addEventListener('click', async () => {
    const pre = [...document.querySelectorAll('.code pre')].find((p) => !p.hidden);
    const text = pre.textContent.split('\n').filter((l) => !l.startsWith('#')).join('\n').replace(/\n{2,}/g, '\n').trim();
    try { await navigator.clipboard.writeText(text); copy.textContent = L.copied; } catch { copy.textContent = L.manual; }
    setTimeout(() => (copy.textContent = copy.dataset.label), 1600);
  });
})();
