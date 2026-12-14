// Run: node --test agent/voice-url.test.mjs
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { pickAudioURL } from './voice-url.mjs'

const real = {
  all_completed: true,
  has_failures: false,
  generations: [
    {
      id: 'g1',
      status: 'completed',
      model_id: 'eleven_v4',
      duration_secs: 5.84,
      content_url: 'https://elevenlabsusercontent.com/x/content.mp3?response-content-disposition=attachment&Expires=1&Signature=a',
      thumbnail_url: 'https://elevenlabsusercontent.com/x/content.mp3?Expires=1&Signature=b',
    },
  ],
  media: [
    {
      generation_id: 'g1',
      kind: 'audio',
      url: 'https://elevenlabsusercontent.com/x/content.mp3?Expires=1&Signature=c',
      master_url: 'https://elevenlabsusercontent.com/x/master.wav',
      duration_secs: 5.84,
    },
  ],
}

test('media audio url comes first', () => {
  assert.equal(pickAudioURL(real), real.media[0].url)
})

test('falls back to content_url of a completed generation', () => {
  assert.equal(pickAudioURL({ ...real, media: [] }), real.generations[0].content_url)
  assert.equal(pickAudioURL({ ...real, media: [{ kind: 'image', url: 'https://x/y.png' }] }), real.generations[0].content_url)
})

test('nothing yet, not https, or still running', () => {
  assert.equal(pickAudioURL({ all_completed: false, generations: [{ status: 'running' }] }), '')
  assert.equal(pickAudioURL({ generations: [{ status: 'running', content_url: 'https://x/a.mp3' }] }), '')
  assert.equal(pickAudioURL({ media: [{ kind: 'audio', url: 'http://x/a.mp3' }] }), '')
  assert.equal(pickAudioURL(null), '')
  // the generate answer has no audio
  assert.equal(pickAudioURL({ flow_id: 'f', session_ids: ['s'], poll_after_seconds: 3 }), '')
})
