// Which Claude Code the Agent SDK runs.
//
// The SDK ships its own copy of Claude Code. That copy reads an old token file
// (~/.config/anthropic/credentials/default.json) before the Claude login, and
// when that token has expired every call hangs on retries. The Claude Code
// installed on this Mac uses the normal Claude subscription login, so we run
// that one. The bridge sets CLAUDE_BIN to its path; when it is not set, the
// SDK falls back to its own copy.
export const claudeOptions = process.env.CLAUDE_BIN
  ? { pathToClaudeCodeExecutable: process.env.CLAUDE_BIN }
  : {}
