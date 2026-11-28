// Claude Agent SDK sidecar: describe ONE image.
//
// The image goes in as an image content block. Claude gets no tools at all,
// so a prompt hidden inside a picture cannot make it read or run anything.
//
// Auth: uses the local Claude subscription (Max/Pro). Do NOT set
//   ANTHROPIC_API_KEY. The bridge strips it and sets CLAUDE_BIN.
//
// Input:  one JSON object on stdin: {path, mime, prompt, model}
// Output: the description text on stdout.

import { readFile } from 'node:fs/promises'
import { query } from '@anthropic-ai/claude-agent-sdk'
import { claudeOptions } from './claude-bin.mjs'

const raw = await new Promise((resolve, reject) => {
  let buf = ''
  process.stdin.setEncoding('utf8')
  process.stdin.on('data', (d) => (buf += d))
  process.stdin.on('end', () => resolve(buf))
  process.stdin.on('error', reject)
})

let input
try {
  input = JSON.parse(raw)
} catch (e) {
  process.stderr.write('bad input: ' + e.message + '\n')
  process.exit(2)
}

let data
try {
  data = (await readFile(input.path)).toString('base64')
} catch (e) {
  process.stderr.write('cannot read image: ' + e.message + '\n')
  process.exit(2)
}

async function* oneMessage() {
  yield {
    type: 'user',
    parent_tool_use_id: null,
    message: {
      role: 'user',
      content: [
        { type: 'image', source: { type: 'base64', media_type: input.mime || 'image/jpeg', data } },
        { type: 'text', text: input.prompt },
      ],
    },
  }
}

const response = query({
  prompt: oneMessage(),
  options: {
    ...claudeOptions,
    systemPrompt: 'You describe one image for a personal task tracker. Reply with the description only.',
    tools: [], // no built-in tools at all
    allowedTools: [],
    disallowedTools: [
      'Bash', 'Read', 'Write', 'Edit', 'NotebookEdit',
      'Glob', 'Grep', 'WebFetch', 'WebSearch', 'Task', 'Agent',
    ],
    permissionMode: 'bypassPermissions',
    maxTurns: 1,
    // No project settings, no CLAUDE.md, no MCP servers: one plain call.
    settingSources: [],
    ...(input.model ? { model: input.model } : {}),
  },
})

let answer = ''
try {
  for await (const msg of response) {
    if (msg.type === 'assistant') {
      for (const block of msg.message?.content || []) {
        if (block.type === 'text' && block.text) answer += block.text
      }
    } else if (msg.type === 'result') {
      if (msg.subtype !== 'success') {
        process.stderr.write('query ended: ' + msg.subtype + '\n')
        process.exit(1)
      }
      if (msg.result) answer = msg.result
    }
  }
} catch (e) {
  process.stderr.write('query failed: ' + (e?.message || e) + '\n')
  process.exit(1)
}

answer = answer.trim()
if (!answer) {
  process.stderr.write('empty answer\n')
  process.exit(1)
}
process.stdout.write(answer + '\n')
