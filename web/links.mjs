// Capture post links from X/Twitter and common embed/mirror wrappers, including /i/web/status and /i/status shares.
const host = '(?:(?:(?:mobile|www|m)\\.)?(?:twitter|x)\\.com|(?:(?:www|mobile|m|d|g|c)\\.)?(?:(?:fxtwitter|vxtwitter|fixupx|fixvx|twittpr|pxtwitter|girlcockx|xcancel)\\.com|nitter\\.net))'
const pathPart = '(?:i\\/web\\/|[\\w]{1,15}\\/)?status(?:es)?\\/([1-9]\\d{0,19})'
const pattern = new RegExp(
  `(?:(?:^|[^\\p{L}\\d_])(https?:\\/\\/${host}\\/${pathPart})|(?:^|[^\\p{L}\\d_@./:-])(${host}\\/${pathPart}))(?=$|[^\\p{L}\\d_-])`,
  'giu'
)
const shortPattern = /(?:(?:^|[^\p{L}\d_])(https?:\/\/t\.co\/([A-Za-z0-9]{4,20}))|(?:^|[^\p{L}\d_@./:-])(t\.co\/([A-Za-z0-9]{4,20})))(?=$|[^\p{L}\d_-])/giu

export function parseLinks(text) {
  const posts = new Map()
  for (const m of text.matchAll(pattern)) {
    const link = m[1] || m[3]
    const id = m[2] || m[4]
    if (posts.has(id)) continue
    posts.set(id, { id, url: link.replace(/^(?:https?:\/\/)?/i, 'https://') })
    if (posts.size === 5) break
  }
  return [...posts.values()]
}

export function parseShortLinks(text) {
  const codes = new Map()
  for (const m of text.matchAll(shortPattern)) {
    const link = m[1] || m[3]
    const code = m[2] || m[4]
    if (codes.has(code)) continue
    codes.set(code, { code, url: link.replace(/^(?:https?:\/\/)?/i, 'https://') })
    if (codes.size === 5) break
  }
  return [...codes.values()]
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
