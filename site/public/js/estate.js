(() => {
  const clients = [['Northwind Logistics', 22], ['Acme Retail', 31], ['Helios Energy', 18], ['Boreal Foods', 12], ['Quanta Insurance', 27], ['Vela Health', 9], ['Orion Media', 16], ['Kestrel Bank', 34], ['Lumen Travel', 14], ['Atlas Mining', 11], ['Nimbus Games', 20], ['Tierra Agro', 8], ['Cobalt Labs', 15], ['Marea Ports', 10]];
  const bars = ['var(--s1)', 'var(--s3)', 'var(--s4)', 'var(--s2)', 'var(--s5)', 'var(--s7)'];
  let seed = 7; const rnd = () => ((seed = (seed * 16807) % 2147483647) / 2147483647);
  const root = document.getElementById('estate-in'), estate = document.getElementById('estate');
  if (!root) return;
  const tiles = [];
  const envs = ['prod', 'stg', 'dev', 'data', 'shared', 'sec'];
  const slug = (n) => n.split(' ')[0].toLowerCase().slice(0, 6);
  root.innerHTML = clients.map(([name, n], ci) => {
    let s = `<div class="client" data-c="${ci}"><h6>${name}</h6>`;
    for (let i = 0; i < n; i++) { const gcp = rnd() < .22; tiles.push({ ci, gcp }); const env = envs[Math.floor(rnd() * envs.length)]; s += `<div class="acct ${gcp ? 'gcp' : 'aws'}" style="--bar:${bars[Math.floor(rnd() * bars.length)]}"><span>${slug(name)}-${env}${gcp ? '' : '-' + String(i + 1).padStart(2, '0')}</span></div>`; }
    return s + '</div>';
  }).join('');
  const els = [...root.querySelectorAll('.acct')], cols = [...root.querySelectorAll('.client')];
  const ES = document.documentElement.lang === 'es';
  const plan = ['10.40.0.0/16', 'postgresql < 15', '203.0.113.92', 'php 7.4'].map((q) => {
    const hits = window.cmSearch(q), names = [...new Set(hits.map(([r]) => r[1]))];
    const n = hits.length, c = names.length;
    const sum = ES ? `${n} resultado${n > 1 ? 's' : ''} en ${c} cliente${c > 1 ? 's' : ''}` : `${n} result${n > 1 ? 's' : ''} in ${c} client${c > 1 ? 's' : ''}`;
    const by = q === '203.0.113.92' ? (ES ? ' · creada por j.moreno' : ' · created by j.moreno') : '';
    const seen = new Set(), first = [...hits.filter(([r]) => !seen.has(r[1]) && seen.add(r[1])), ...hits].filter((h, i, l) => l.indexOf(h) === i).slice(0, 3);
    return { q, sum, accounts: [...new Set(hits.map(([r]) => r[3]))], names, list: first.map(([r, h]) => [r[0], `${r[1]} › ${r[3]}${by}`, h.split(' ').find((w) => /^\d/.test(w)) || h]) };
  });
  // Each demo account keeps one tile, in the part of the map that is visible.
  const tile = {};
  plan.forEach((p) => p.accounts.forEach((a) => {
    if (tile[a]) return;
    const client = window.cmSearch(a)[0][0][1], ci = clients.findIndex(([n]) => n === client);
    const own = els.filter((e, i) => tiles[i].ci === ci && !e.dataset.a), el = own[(ci * 3 + a.length) % Math.min(own.length, 12)];
    el.dataset.a = a;
    el.className = `acct ${window.cmGCP.includes(a) ? 'gcp' : 'aws'}`;
    el.firstElementChild.textContent = a;
    tile[a] = el;
  }));
  const fq = document.getElementById('fq'), fsum = document.getElementById('fsum'), flist = document.getElementById('flist');
  const still = matchMedia('(prefers-reduced-motion: reduce)').matches;
  function light(p) {
    estate.classList.add('q');
    els.forEach((e) => e.classList.remove('hit')); cols.forEach((c) => c.classList.remove('has'));
    p.accounts.forEach((a) => tile[a].classList.add('hit'));
    cols.forEach((c, i) => c.classList.toggle('has', p.names.includes(clients[i][0])));
  }
  function show(p) {
    fsum.firstElementChild.textContent = p.sum;
    flist.innerHTML = p.list.map(([n, w, c]) => `<li><span>${n}</span><small>${w}</small><code>${c}</code></li>`).join('');
  }
  show(plan[0]);
  if (still) { light(plan[0]); return; }
  let idx = 0;
  function run() {
    const p = plan[idx % plan.length]; let i = 0;
    fsum.classList.add('out'); flist.classList.add('out'); estate.classList.remove('q');
    fq.textContent = '';
    (function type() {
      fq.textContent = p.q.slice(0, ++i);
      if (i < p.q.length) return setTimeout(type, 50 + rnd() * 50);
      setTimeout(() => { light(p); show(p); fsum.classList.remove('out'); flist.classList.remove('out'); idx++; setTimeout(run, 4200); }, 260);
    })();
  }
  setTimeout(run, 700);
})();
