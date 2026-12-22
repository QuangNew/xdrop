import test from 'node:test'
import assert from 'node:assert/strict'
import { HISTORY_KEY, MAX_HISTORY, pushHistory, removeHistory, loadHistory, saveHistory } from '../web/history.mjs'

function memoryStorage() {
  const map = new Map()
  return {
    getItem: k => (map.has(k) ? map.get(k) : null),
    setItem: (k, v) => map.set(k, String(v)),
    removeItem: k => map.delete(k)
  }
}

const makeItem = (id, idx = 1, savedAt = id) => ({
  uid: `${id}/${idx}`,
  postId: String(id),
  author: `user${id}`,
  index: idx - 1,
  total: 1,
  type: 'video',
  preview: `https://pbs.twimg.com/media/${id}.jpg?name=small`,
  duration: 12,
  directOnly: false,
  selectedKey: `${id}/${idx}/1080`,
  options: [
    { key: `${id}/${idx}/1080`, quality: 1080, extension: 'mp4', src: `https://video.twimg.com/vid/1080x1920/${id}.mp4` },
    { key: `${id}/${idx}/720`, quality: 720, extension: 'mp4', src: `https://video.twimg.com/vid/720x1280/${id}.mp4` }
  ],
  savedAt
})

test('keep at most 3 most recent media items in newest-first order and deduplicate by uid', () => {
  assert.equal(MAX_HISTORY, 3)
  let list = []
  list = pushHistory(list, makeItem(1))
  list = pushHistory(list, makeItem(2))
  list = pushHistory(list, makeItem(3))
  list = pushHistory(list, makeItem(4))
  assert.deepEqual(list.map(x => x.uid), ['4/1', '3/1', '2/1'])

  // Re-adding an existing item bumps it to the top without duplicating.
  list = pushHistory(list, { ...makeItem(2, 1, 999), selectedKey: '2/1/720' })
  assert.deepEqual(list.map(x => x.uid), ['2/1', '4/1', '3/1'])
  assert.equal(list[0].selectedKey, '2/1/720')

  list = removeHistory(list, '4/1')
  assert.deepEqual(list.map(x => x.uid), ['2/1', '3/1'])
})

test('persist and sanitize history in localStorage without a database', () => {
  const storage = memoryStorage()
  const saved = saveHistory([makeItem(10), makeItem(20), makeItem(30), makeItem(40)], storage)
  assert.deepEqual(saved.map(x => x.uid), ['10/1', '20/1', '30/1'])
  assert.deepEqual(loadHistory(storage).map(x => x.uid), ['10/1', '20/1', '30/1'])

  // Corrupt or invalid entries are safely ignored.
  storage.setItem(HISTORY_KEY, 'not-json')
  assert.deepEqual(loadHistory(storage), [])

  storage.setItem(HISTORY_KEY, JSON.stringify([{ bad: true }, makeItem(50), makeItem(50), makeItem(60)]))
  assert.deepEqual(loadHistory(storage).map(x => x.uid), ['50/1', '60/1'])

  // Saving empty list clears the key.
  saveHistory([], storage)
  assert.equal(storage.getItem(HISTORY_KEY), null)
})
