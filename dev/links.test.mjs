import test from 'node:test'
import assert from 'node:assert/strict'
import { parseLinks, parseShortLinks, choose, clipboardText } from '../web/links.mjs'

test('extract up to five distinct posts, stripping tracking and media suffixes', () => {
  const posts = parseLinks([
    'Văn bản https://example.com/u/status/96',
    'https://mobile.twitter.com/Example_23/status/1585341984679469056?s=20',
    'https://x.com/i/web/status/1585341984679469056',
    '(https://x.com/i/status/32/video/1),twitter.com/A/status/33.',
    'www.x.com/status/34/photos/1', 'x.com/Hello/statuses/35', 'x.com/i/status/36'
  ].join('\n'))
  assert.deepEqual(posts.map(post => post.id), ['1585341984679469056','32','33','34','35'])
  assert.equal(posts[0].url, 'https://mobile.twitter.com/Example_23/status/1585341984679469056')
})

test('ignore profile links, unrelated text, incomplete links and invalid IDs', () => {
  for (const text of ['https://otherx.com/status/1','https://x.com/username',
    'https://x.com/a/status/123xxx','https://test.x.com/u/status/3',
    'twitter.com/u/status/0', 'x.com/i/status/111111111111111111111', 'hello']) {
    assert.deepEqual(parseLinks(text), [])
  }
})

test('a clipboard containing multiple items can mix text, URLs and non-text', async () => {
  const item = (type, text) => ({ types: [type], getType: () => new Blob([text]) })
  const clipboard = { read: async () => [
    item('image/png', ''), item('text/plain', 'x.com/u/status/11\nx.com/i/status/12'),
    item('text/plain', 'text'), item('text/uri-list', 'https://twitter.com/u/status/13'),
    item('text/plain', 'x.com/i/status/14'), item('text/plain', 'x.com/i/status/15')
  ] }
  assert.deepEqual(parseLinks(await clipboardText(clipboard)).map(p => p.id), ['11','12','13','14','15'])
  assert.equal(await clipboardText({ readText: async () => 'url' }), 'url')
})

test('use the selected quality and never synthesize a missing resolution', () => {
  const q = (list, pref) => choose(list.map(quality => ({ quality })),pref).quality
  assert.equal(q([2160,1080,720,360], 'high'),2160)
  assert.equal(q([2160,1080,720,360], 'low'),360)
  assert.equal(q([2160,1080,720,360], 'default'),1080)
  assert.equal(q([720,360], 'default'),720)
  assert.equal(q([2160,720,360], 'default'),720)
  assert.equal(q([2160,1440], 'default'),1440)
  assert.equal(q([0], 'default'),0)
})

test('extract links from embed wrappers, punctuation prefixes, fragments and t.co shortlinks', () => {
  const posts = parseLinks([
    'Link:https://x.com/elonmusk/status/1585341984679469056?s=20',
    'https://vxtwitter.com/DailyFennecs/status/2120450826636317049#m',
    'https://fxtwitter.com/SpaceX/status/1848831595014459513/en',
    'video-https://fixupx.com/user/status/999888777',
    'https://xcancel.com/user/status/111222333',
  ].join('\n'))
  assert.deepEqual(posts.map(p => p.id), [
    '1585341984679469056',
    '2120450826636317049',
    '1848831595014459513',
    '999888777',
    '111222333',
  ])
  const shorts = parseShortLinks('Xem video:https://t.co/D68z4K2wq7 và t.co/AbCd123456')
  assert.deepEqual(shorts.map(s => s.code), ['D68z4K2wq7', 'AbCd123456'])
  assert.deepEqual(parseShortLinks('https://not-t.co/D68z4K2wq7'), [])
})
