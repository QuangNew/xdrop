// Intercept only XDrop's download and transfer status requests. The CDN bytes
// flow directly into the browser download manager with stream backpressure.
const active = new Map()

self.addEventListener('install', event => event.waitUntil(self.skipWaiting()))
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()))

const ALLOWED_SUFFIXES = [
  '.fbcdn.net',
  '.cdninstagram.com',
  '.tiktokcdn.com',
  '.tiktokcdn-us.com',
  '.tiktokcdn-eu.com',
  '.tiktokcdn-in.com',
  '.tiktokcdn-asia.com',
  '.tiktokv.com',
  '.tiktokv.us',
  '.byteoversea.com',
  '.ibyteimg.com',
  '.ibytedtos.com',
  '.muscdn.com',
  '.tikwm.com'
]

function mediaURL(raw) {
  try {
    const url = new URL(raw)
    if (url.username || url.password || url.protocol !== 'https:') return
    const host = url.hostname.toLowerCase()
    if (host === 'video.twimg.com' && url.pathname.endsWith('.mp4')) return url
    if (host === 'pbs.twimg.com' && url.pathname.startsWith('/media/')) return url
    if (host === 'cdninstagram.com') return url
    if (ALLOWED_SUFFIXES.some(s => host.endsWith(s) && host.length > s.length)) return url
  } catch {}
}

function extFromContentType(type, finalUrl) {
  const mapped = {
    'video/mp4': 'mp4',
    'image/jpeg': 'jpg',
    'image/png': 'png',
    'image/webp': 'webp',
    'image/gif': 'gif'
  }[type]
  if (mapped) return mapped
  if (type === 'application/octet-stream' && finalUrl) {
    try {
      const m = /\.(mp4|jpg|jpeg|png|webp|gif)$/i.exec(new URL(finalUrl).pathname)
      if (m) return m[1].toLowerCase() === 'jpeg' ? 'jpg' : m[1].toLowerCase()
    } catch {}
  }
}

function buildFilename(post, index, quality, ext) {
  let prefix = 'X_'
  let id = post
  if (post.startsWith('tt_')) { prefix = 'TT_'; id = post.slice(3) }
  else if (post.startsWith('ig_')) { prefix = 'IG_'; id = post.slice(3) }
  else if (post.startsWith('fb_')) { prefix = 'FB_'; id = post.slice(3) }
  return prefix + id + '_' + index + (quality === '0' ? '' : '_' + quality + 'p') + '.' + ext
}

async function fromCDN(source, parts, finish) {
  const abort = new AbortController()
  const timer = setTimeout(() => abort.abort(), 15000)
  let res
  try {
    res = await fetch(source, {
      signal: abort.signal, mode: 'cors', credentials: 'omit', redirect: 'follow', referrerPolicy: 'no-referrer'
    })
  } finally {
    clearTimeout(timer)
  }
  const finalURL = res.url || source.href
  if (!mediaURL(finalURL)) {
    abort.abort()
    throw new Error('Disallowed redirect host')
  }
  const type = res.headers.get('Content-Type')?.split(';')[0].trim().toLowerCase()
  const ext = extFromContentType(type, finalURL)
  if (res.status !== 200 || !ext || !res.body) {
    abort.abort()
    throw new Error('Media unavailable')
  }
  const [, post, index, quality] = parts
  const name = buildFilename(post, index, quality, ext)
  const headers = new Headers({
    'Content-Type': 'application/octet-stream',
    'Content-Disposition': 'attachment; filename="' + name + '"',
    'Cache-Control': 'no-store',
    'X-Content-Type-Options': 'nosniff'
  })
  const size = res.headers.get('Content-Length')
  if (size) headers.set('Content-Length', size)
  const stream = new TransformStream()
  res.body.pipeTo(stream.writable).then(() => finish('sent'), () => finish('failed'))
  return new Response(stream.readable, { headers })
}

async function report(status, request) {
  let timer
  const heartbeat = new Promise(resolve => { timer = setTimeout(() => resolve('sending'), 10000) })
  const value = await Promise.race([status, heartbeat])
  clearTimeout(timer)
  if (value === 'proxy') return fetch(request)
  return new Response(value, { headers: { 'Cache-Control': 'no-store' } })
}

self.addEventListener('fetch', event => {
  const request = event.request
  const url = new URL(request.url)
  if (url.origin !== self.location.origin || request.method !== 'GET') return
  if (url.pathname.startsWith('/api/transfers/')) {
    const status = active.get(url.pathname.split('/').at(-1))
    if (status) event.respondWith(report(status, request))
    return
  }
  const parts = /^\/download\/((?:(?:tt|ig|fb)_)?[A-Za-z0-9_-]{1,45})\/([1-9]\d?)\/(\d{1,5})$/.exec(url.pathname)
  const id = url.searchParams.get('transfer')
  if (!parts || !/^[a-f0-9]{32}$/.test(id) || request.headers.has('Range')) return
  const source = mediaURL(url.searchParams.get('src'))
  if (!source) return

  let finish
  const result = new Promise(resolve => { finish = resolve })
  active.set(id, result)
  event.waitUntil(result.then(() => {
    setTimeout(() => active.delete(id), 60000)
  }))
  event.respondWith(fromCDN(source, parts, finish).catch(() => {
    if (url.searchParams.get('directOnly') === '1') {
      finish('failed')
      return new Response(null, { status: 502 })
    }
    // No headers committed yet. Use the server's own validated media lookup.
    active.delete(id)
    finish('proxy')
    url.searchParams.delete('src')
    return fetch(url)
  }))
})
