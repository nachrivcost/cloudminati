import { getCollection, type CollectionEntry } from 'astro:content';
import { sectionOrder, type Lang } from '../i18n';

export type Doc = CollectionEntry<'docs'>;
export const slugOf = (d: Doc) => d.id.split('/')[1];

export async function docsFor(lang: Lang): Promise<Doc[]> {
  const all = await getCollection('docs', (d) => d.id.startsWith(`${lang}/`));
  return all.sort((a, b) => sectionOrder.indexOf(a.data.section) - sectionOrder.indexOf(b.data.section) || a.data.order - b.data.order);
}

export function grouped(docs: Doc[]) {
  const out: [string, Doc[]][] = [];
  for (const d of docs) {
    const last = out[out.length - 1];
    if (last && last[0] === d.data.section) last[1].push(d);
    else out.push([d.data.section, [d]]);
  }
  return out;
}
