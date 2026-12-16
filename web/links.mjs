// Capture only post links, including X's /i/web/status and /i/status shares.
const pattern = /(?:^|[^\p{L}\d_@./:-])((?:https?:\/\/)?(?:(?:mobile|www|m)\.)?(?:twitter|x)\.com\/(?:i\/web\/|[\w]{1,15}\/)?status(?:es)?\/([1-9]\d{0,19}))(?=$|[^\p{L}\d_-])/giu

export function parseLinks(text) {
  const posts = new Map()
  for (const [, link, id] of text.matchAll(pattern)) {
    if (posts.has(id)) continue
    posts.set(id, { id, url: link.replace(/^(?:https?:\/\/)?/i, 'https://') })
    if (posts.size === 5) break
  }
  return [...posts.values()]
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
