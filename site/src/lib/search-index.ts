import { render } from 'astro:content';
import { docsBase, sections, type Lang } from '../i18n';
import { docsFor, slugOf } from './docs';

export interface Entry { p: string; h: string; s: string; u: string; t: string }

const plain = (md: string) => md
  .replace(/```\w*\n?/g, ' ')
  .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
  .replace(/^\s*\|?[\s|:-]+\|?\s*$/gm, ' ')
  .replace(/\*\*|\\(?=[|])/g, '')
  .replace(/[`|]/g, ' ')
  .replace(/^\s*(?:[-*>#]+|\d+\.)\s/gm, ' ')
  .replace(/\s+/g, ' ')
  .trim();

// One entry per h2 and h3, in page order, plus one for the introduction of each page.
export async function searchIndex(lang: Lang): Promise<Entry[]> {
  const out: Entry[] = [];
  for (const doc of await docsFor(lang)) {
    const { headings } = await render(doc);
    const page = { p: doc.data.title, s: sections[lang][doc.data.section] };
    const url = `${docsBase(lang)}${slugOf(doc)}/`;
    let entry: Entry = { ...page, h: '', u: url, t: `${doc.data.description} ` };
    let fence = false, n = 0;
    const push = () => out.push({ ...entry, t: plain(entry.t) });
    for (const line of (doc.body ?? '').split('\n')) {
      if (/^\s*```/.test(line)) fence = !fence;
      const m = !fence && /^(#{1,6})\s/.exec(line);
      if (!m) { entry.t += `${line}\n`; continue; }
      const h = headings[n++];
      if (h.depth > 3) { entry.t += `${h.text}\n`; continue; }
      push();
      entry = { ...page, h: h.text, u: `${url}#${h.slug}`, t: '' };
    }
    push();
    if (n !== headings.length) throw new Error(`${doc.id}: ${n} headings indexed, ${headings.length} rendered`);
  }
  return out;
}
