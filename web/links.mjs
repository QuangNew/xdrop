// Capture post links from X/Twitter, TikTok, Instagram, and Facebook (plus common embed wrappers).
const xHost = '(?:(?:(?:mobile|www|m)\\.)?(?:twitter|x)\\.com|(?:(?:www|mobile|m|d|g|c)\\.)?(?:(?:fxtwitter|vxtwitter|fixupx|fixvx|twittpr|pxtwitter|girlcockx|xcancel)\\.com|nitter\\.net))'
const xPath = '(?:i\\/web\\/|[\\w]{1,15}\\/)?status(?:es)?\\/([1-9]\\d{0,19})'

const ttHost = '(?:(?:www|m)\\.)?(?:tiktok|tnktok|vxtiktok)\\.com|(?:a\\.)?tnktok\\.com'
const ttPath = '(?:@[^\\s/?#]+\\/(?:video|photo)|v|embed\\/v2)\\/([1-9]\\d{4,24})(?:\\.html)?'

const igHost = '(?:(?:www|m)\\.)?(?:instagram|fxinstagram|kkinstagram|ddinstagram)\\.com'
const igPath = '(?:[A-Za-z0-9._]{1,30}\\/)?(?:p|reel|reels|tv)\\/([A-Za-z0-9_-]{5,40})'

const fbHost = '(?:(?:www|m|web|mbasic)\\.)?facebook\\.com'
const fbPath = '(?:reel\\/|watch\\/?\\?(?:[^\\s#&]*&)*v=|video\\.php\\?(?:[^\\s#&]*&)*v=|[^\\s/?#]+\\/videos\\/(?:[^\\s/?#]+\\/)?)([1-9]\\d{4,24})'

function buildMatcher(hostExpr, pathExpr) {
  return new RegExp(
    `(?:(?:^|[^\\p{L}\\d_])(https?:\\/\\/(?:${hostExpr})\\/${pathExpr})|(?:^|[^\\p{L}\\d_@./:-])((?:${hostExpr})\\/${pathExpr}))(?=$|[^\\p{L}\\d_-])`,
    'giu'
  )
}

const matchers = [
  { prefix: '', re: buildMatcher(xHost, xPath) },
  { prefix: 'tt_', re: buildMatcher(ttHost, ttPath) },
  { prefix: 'ig_', re: buildMatcher(igHost, igPath) },
  { prefix: 'fb_', re: buildMatcher(fbHost, fbPath) }
]

const shortPattern = new RegExp(
  '(?:(?:^|[^\\p{L}\\d_])(https?:\\/\\/(?:t\\.co\\/[A-Za-z0-9]{4,20}|(?:vt|vm)\\.tiktok\\.com\\/[A-Za-z0-9_-]{4,32}|(?:www\\.|m\\.)?tiktok\\.com\\/t\\/[A-Za-z0-9_-]{4,32}|fb\\.watch\\/[A-Za-z0-9_-]{4,32}|(?:www\\.|m\\.|web\\.)?facebook\\.com\\/share\\/(?:[rvp]\\/)?[A-Za-z0-9_-]{4,40}|(?:www\\.|m\\.)?instagram\\.com\\/share\\/(?:(?:p|reel)\\/)?[A-Za-z0-9_-]{4,40}))' +
  '|(?:^|[^\\p{L}\\d_@./:-])((?:t\\.co\\/[A-Za-z0-9]{4,20}|(?:vt|vm)\\.tiktok\\.com\\/[A-Za-z0-9_-]{4,32}|(?:www\\.|m\\.)?tiktok\\.com\\/t\\/[A-Za-z0-9_-]{4,32}|fb\\.watch\\/[A-Za-z0-9_-]{4,32}|(?:www\\.|m\\.|web\\.)?facebook\\.com\\/share\\/(?:[rvp]\\/)?[A-Za-z0-9_-]{4,40}|(?:www\\.|m\\.)?instagram\\.com\\/share\\/(?:(?:p|reel)\\/)?[A-Za-z0-9_-]{4,40})))' +
  '(?=$|[^\\p{L}\\d_-])',
  'giu'
)

export function parseLinks(text) {
  const hits = []
  for (const { prefix, re } of matchers) {
    for (const m of text.matchAll(re)) {
      const link = m[1] || m[3]
      const rawId = m[2] || m[4]
      if (!link || !rawId) continue
      // Avoid mis-matching Instagram /share/ paths as user/p/ or user/reel/
      if (prefix === 'ig_' && /\/share\/(?:p|reel)\//i.test(link)) continue
      hits.push({
        pos: m.index ?? 0,
        id: prefix + rawId,
        url: link.replace(/^(?:https?:\/\/)?/i, 'https://')
      })
    }
  }
  hits.sort((a, b) => a.pos - b.pos)
  const posts = new Map()
  for (const h of hits) {
    if (posts.has(h.id)) continue
    posts.set(h.id, { id: h.id, url: h.url })
    if (posts.size === 5) break
  }
  return [...posts.values()]
}

export function parseShortLinks(text) {
  const found = new Map()
  for (const m of text.matchAll(shortPattern)) {
    const raw = m[1] || m[2]
    if (!raw) continue
    const url = raw.replace(/^(?:https?:\/\/)?/i, 'https://')
    const key = url.toLowerCase()
    if (found.has(key)) continue
    const code = url.split('/').filter(Boolean).at(-1) || ''
    found.set(key, { code, url })
    if (found.size === 5) break
  }
  return [...found.values()]
}

// The API returns available files in descending order by short edge.
export function choose(options, preference) {
  if (preference === 'high') return options[0]
  if (preference === 'low') return options.at(-1)
  return options.find(o => o.quality <= 1080) ?? options.at(-1)
}

export async function clipboardText(clipboard) {
  if (clipboard.read) {
    try {
      const items = await clipboard.read()
      const texts = await Promise.all(items.map(async item => {
        const type = item.types.find(t => t === 'text/plain' || t === 'text/uri-list')
        if (!type) return ''
        return (await item.getType(type)).text()
      }))
      if (texts.some(Boolean)) return texts.join('\n')
    } catch (error) {
      if (error.name === 'NotAllowedError' || !clipboard.readText) throw error
    }
  }
  return clipboard.readText()
}
