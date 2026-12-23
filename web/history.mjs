export const HISTORY_KEY = 'xdrop.recent'
export const MAX_HISTORY = 10

function validOption(opt) {
  return Boolean(
    opt &&
    typeof opt.key === 'string' && opt.key &&
    typeof opt.extension === 'string' && opt.extension &&
    (typeof opt.src === 'string' || opt.src == null)
  )
}

export function normalizeEntry(raw) {
  if (!raw || typeof raw !== 'object') return null
  if (typeof raw.uid !== 'string' || !raw.uid) return null
  if (!Array.isArray(raw.options)) return null
  const options = raw.options.filter(validOption).map(o => ({
    key: o.key,
    quality: Number(o.quality) || 0,
    extension: o.extension,
    src: typeof o.src === 'string' ? o.src : '',
    width: Number(o.width) || 0,
    height: Number(o.height) || 0
  }))
  if (!options.length) return null
  const type = raw.type === 'video' || raw.type === 'gif' || raw.type === 'photo' ? raw.type : 'video'
  const selectedKey = options.some(o => o.key === raw.selectedKey) ? raw.selectedKey : options[0].key
  return {
    uid: raw.uid,
    postId: typeof raw.postId === 'string' ? raw.postId : raw.uid.split('/')[0],
    author: typeof raw.author === 'string' ? raw.author : '',
    index: Number.isInteger(raw.index) && raw.index >= 0 ? raw.index : 0,
    total: Number.isInteger(raw.total) && raw.total > 0 ? raw.total : 1,
    type,
    preview: typeof raw.preview === 'string' ? raw.preview : '',
    duration: Number.isFinite(raw.duration) && raw.duration > 0 ? raw.duration : 0,
    directOnly: raw.directOnly === true,
    selectedKey,
    options,
    savedAt: Number.isFinite(raw.savedAt) ? raw.savedAt : Date.now()
  }
}

export function pushHistory(list, item) {
  const entry = normalizeEntry(item)
  if (!entry) return Array.isArray(list) ? list.slice(0, MAX_HISTORY) : []
  const current = Array.isArray(list) ? list.map(normalizeEntry).filter(Boolean) : []
  return [entry, ...current.filter(x => x.uid !== entry.uid)].slice(0, MAX_HISTORY)
}

export function removeHistory(list, uid) {
  const current = Array.isArray(list) ? list.map(normalizeEntry).filter(Boolean) : []
  return current.filter(x => x.uid !== uid).slice(0, MAX_HISTORY)
}

export function loadHistory(storage = globalThis.localStorage) {
  try {
    const raw = storage?.getItem(HISTORY_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw)
    if (!Array.isArray(parsed)) return []
    const seen = new Set()
    const out = []
    for (const item of parsed) {
      const entry = normalizeEntry(item)
      if (!entry || seen.has(entry.uid)) continue
      seen.add(entry.uid)
      out.push(entry)
      if (out.length === MAX_HISTORY) break
    }
    return out
  } catch {
    return []
  }
}

export function saveHistory(list, storage = globalThis.localStorage) {
  try {
    const clean = Array.isArray(list) ? list.map(normalizeEntry).filter(Boolean).slice(0, MAX_HISTORY) : []
    if (clean.length) storage?.setItem(HISTORY_KEY, JSON.stringify(clean))
    else storage?.removeItem(HISTORY_KEY)
    return clean
  } catch {
    return []
  }
}
