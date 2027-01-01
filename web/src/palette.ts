// Categorical colors follow the entity, never its rank (validated slots in theme.css).

export const series = (n: number) => `var(--cm-s${n})`
export const OTHER = 'var(--cm-other)'

const typeSlot: Record<string, number> = {
  vm: 1,
  object_storage: 2,
  serverless_function: 3,
  vpc: 4,
  managed_db: 5,
  load_balancer: 6,
  k8s_cluster: 7,
  cdn: 8,
}

export function typeColor(type: string): string {
  const slot = typeSlot[type]
  return slot ? series(slot) : OTHER
}

const providerSlot: Record<string, number> = { aws: 1, gcp: 2, synthetic: 7 }

export function providerColor(p: string): string {
  const slot = providerSlot[p]
  return slot ? series(slot) : OTHER
}

const languageSlot: [string, string, number][] = [
  ['python', 'Python', 1],
  ['nodejs', 'Node.js', 2],
  ['java', 'Java', 3],
  ['dotnet', '.NET', 4],
  ['ruby', 'Ruby', 5],
  ['go', 'Go', 6],
  ['provided', 'Runtime propio', 7],
]

// language groups a function runtime such as "python3.12" (Lambda) or "python312" (Cloud Functions) by its language.
export function language(runtime: string): { key: string; label: string; color: string } {
  for (const [prefix, label, slot] of languageSlot) {
    if (runtime.startsWith(prefix)) return { key: prefix, label, color: series(slot) }
  }
  return { key: 'other', label: 'Otros', color: OTHER }
}
