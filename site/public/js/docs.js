(() => {
  const ES = document.documentElement.lang === 'es';
  const nav = document.getElementById('docnav');
  if (nav && matchMedia('(max-width: 820px)').matches) nav.open = false;
  const cur = nav?.querySelector('[aria-current]');
  if (cur && nav.scrollHeight > nav.clientHeight) nav.scrollTop = cur.offsetTop - nav.offsetTop - nav.clientHeight / 2;
  document.querySelectorAll('.prose h2[id], .prose h3[id]').forEach((h) => {
    const a = document.createElement('a');
    a.className = 'anchor'; a.href = '#' + h.id; a.textContent = '#';
    a.setAttribute('aria-label', (ES ? 'Enlace a ' : 'Link to ') + h.textContent);
    h.appendChild(a);
  });
  document.querySelectorAll('.prose pre').forEach((pre) => {
    const b = document.createElement('button');
    b.type = 'button'; b.className = 'copy'; b.textContent = ES ? 'Copiar' : 'Copy';
    b.addEventListener('click', async () => {
      try { await navigator.clipboard.writeText(pre.querySelector('code').innerText); b.textContent = ES ? 'Copiado' : 'Copied'; }
      catch { b.textContent = ES ? 'Selecciona y copia' : 'Select and copy'; }
      setTimeout(() => (b.textContent = ES ? 'Copiar' : 'Copy'), 1600);
    });
    pre.appendChild(b);
  });
  const links = [...document.querySelectorAll('.toc a[href^="#"]')];
  if (!links.length || !('IntersectionObserver' in window)) return;
  const map = new Map(links.map((a) => [decodeURIComponent(a.hash.slice(1)), a]));
  const io = new IntersectionObserver((es) => {
    for (const e of es) if (e.isIntersecting) { links.forEach((l) => l.classList.remove('on')); map.get(e.target.id)?.classList.add('on'); }
  }, { rootMargin: '-80px 0px -70% 0px' });
  document.querySelectorAll('.prose h2[id], .prose h3[id]').forEach((h) => io.observe(h));
})();
