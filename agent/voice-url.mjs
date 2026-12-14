// pickAudioURL finds the audio link in a creative_get_flow_run_status answer.
//
// Real shape (2026-12-14):
//   { all_completed, has_failures,
//     generations: [{ id, status, content_url, thumbnail_url, ... }],
//     media: [{ generation_id, kind: "audio", url, master_url, ... }] }
// Order: media[].url with kind "audio", then generations[].content_url of a
// completed take. Only https links. "" when there is none yet.
export function pickAudioURL(status) {
  if (!status || typeof status !== 'object') return ''
  const https = (u) => (typeof u === 'string' && u.startsWith('https://') ? u : '')
  for (const m of Array.isArray(status.media) ? status.media : []) {
    if (m && m.kind === 'audio' && https(m.url)) return m.url
  }
  for (const g of Array.isArray(status.generations) ? status.generations : []) {
    if (g && (!g.status || g.status === 'completed') && https(g.content_url)) return g.content_url
  }
  return ''
}
