(() => {
  const root = document.querySelector('.dsearch');
  if (!root) return;
  const input = root.querySelector('input');
  const panel = root.querySelector('.dsearch-panel');
  const list = root.querySelector('ul');
  const status = root.querySelector('p');
  const MAX = 8;
  let index, loading, sel = -1, items = [];

  const fold = (s) => s.normalize('NFD').replace(/[\u0300-\u036f]/g, '').toLowerCase();
  const load = () => (loading ??= fetch(root.dataset.index)
    .then((r) => { if (!r.ok) throw new Error(r.status); return r.json(); })
    .then((d) => { index = d.map((e) => ({ ...e, fp: fold(e.p), fh: fold(e.h), ft: fold(e.t) })); })
    .catch((e) => { loading = undefined; throw e; }));

  function score(e, words, phrase) {
    let n = 0;
    for (const w of words) {
      const inHead = e.fh.includes(w), inPage = e.fp.includes(w), inText = e.ft.includes(w);
      if (!inHead && !inPage && !inText) return 0;
      n += (inHead ? 8 : 0) + (inPage ? (e.h ? 3 : 10) : 0) + Math.min(e.ft.split(w).length - 1, 4);
    }
    if (/\/docs\/(busqueda|sintaxis-busqueda|problemas|search|search-syntax|troubleshooting)\//.test(e.u)) n += 2;
    if (e.fh.includes(phrase) || (!e.h && e.fp.includes(phrase))) n += 12;
    else if (e.ft.includes(phrase)) n += 4;
    return n;
  }

  // Marks the words in the original text; folding keeps the length except for accents, removed one by one.
  function marked(el, text, words) {
    const map = [];
    let f = '';
    [...text].forEach((c, i) => { for (const x of fold(c)) { f += x; map.push(i); } });
    const chars = [...text], on = new Array(chars.length).fill(false);
    for (const w of words) for (let i = f.indexOf(w); i >= 0; i = f.indexOf(w, i + w.length)) for (let k = i; k < i + w.length; k++) on[map[k]] = true;
    for (let i = 0; i < chars.length;) {
      let j = i;
      while (j < chars.length && on[j] === on[i]) j++;
      const s = chars.slice(i, j).join('');
      if (on[i]) { const m = document.createElement('mark'); m.textContent = s; el.append(m); } else el.append(s);
      i = j;
    }
  }

  function snippet(e, words) {
    const at = Math.min(...words.map((w) => e.ft.indexOf(w)).filter((i) => i >= 0), Infinity);
    const from = at === Infinity || at < 50 ? 0 : e.t.indexOf(' ', at - 40) + 1;
    return (from ? '… ' : '') + e.t.slice(from, from + 130) + (e.t.length > from + 130 ? ' …' : '');
  }

  function pick(i) {
    items[sel]?.setAttribute('aria-selected', 'false');
    sel = i;
    const it = items[sel];
    if (!it) { input.removeAttribute('aria-activedescendant'); return; }
    it.setAttribute('aria-selected', 'true');
    it.scrollIntoView({ block: 'nearest' });
    input.setAttribute('aria-activedescendant', it.id);
  }

  function open(on) { panel.hidden = !on; input.setAttribute('aria-expanded', String(on)); if (!on) pick(-1); }

  async function run() {
    const phrase = fold(input.value.trim());
    if (!phrase) { open(false); return; }
    try { await load(); } catch { list.replaceChildren(); items = []; status.textContent = root.dataset.error; open(true); return; }
    if (phrase !== fold(input.value.trim())) return;
    const words = [...new Set(phrase.split(/\s+/))];
    const hits = index.map((e) => [score(e, words, phrase), e]).filter(([n]) => n > 0).sort((a, b) => b[0] - a[0]);
    items = hits.slice(0, MAX).map(([, e], i) => {
      const li = document.createElement('li');
      li.id = `ds-${i}`; li.setAttribute('role', 'option'); li.setAttribute('aria-selected', 'false');
      const a = document.createElement('a');
      a.href = e.u; a.tabIndex = -1;
      const where = document.createElement('small'), title = document.createElement('span'), text = document.createElement('p');
      where.textContent = e.h ? `${e.s} › ${e.p}` : e.s;
      marked(title, e.h || e.p, words);
      marked(text, snippet(e, words), words);
      a.append(where, title, text);
      li.append(a);
      li.addEventListener('mousemove', () => { if (sel !== i) pick(i); });
      return li;
    });
    list.replaceChildren(...items);
    status.textContent = hits.length ? root.dataset.count.replace('{n}', hits.length) : root.dataset.none;
    open(true);
    pick(items.length ? 0 : -1);
  }

  input.addEventListener('focus', () => { load().catch(() => {}); if (input.value.trim()) run(); });
  input.addEventListener('input', run);
  input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      if (!items.length) return;
      e.preventDefault();
      if (panel.hidden) open(true);
      pick((sel + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length);
    } else if (e.key === 'Enter' && !panel.hidden && items[sel]) {
      e.preventDefault(); items[sel].querySelector('a').click();
    } else if (e.key === 'Escape') {
      if (!panel.hidden) { e.preventDefault(); open(false); } else input.blur();
    }
  });
  list.addEventListener('click', (e) => { if (e.target.closest('a')) open(false); });
  document.addEventListener('click', (e) => { if (!root.contains(e.target)) open(false); });
  root.addEventListener('focusout', (e) => { if (e.relatedTarget && !root.contains(e.relatedTarget)) open(false); });
  document.addEventListener('keydown', (e) => {
    if (e.key !== '/' || e.ctrlKey || e.metaKey || e.altKey || e.target.closest('input, textarea, select, [contenteditable]')) return;
    e.preventDefault(); input.focus(); input.select();
  });
})();
