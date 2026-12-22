---
id: 2026-12-22-project-archive-reuse
project: agent-bus-monitor
scope: project
kind: lesson
status: proposed
created: 2026-12-22
last_verified: 2026-12-22
author: codex
confidence: verified
---
# Project names can reopen old chats

## Finding/decision

At 674d06436 a clean Redis deletion leaves the local history directory in place. Busmon can load the previous project's messages into the chat of a new project with the same name.

## When it applies

Check archive ownership before opening or appending history, especially after name reuse or a broker switch. An archive ID alone can be republished by the dispatcher from a retained cursor.

## Evidence

- [Deletion](https://github.com/netbja/agent-bus-monitor/blob/674d06436/cmd/busmon/main.go#L380-L399), [chat load](https://github.com/netbja/agent-bus-monitor/blob/674d06436/cmd/busmon/chat.go#L412-L449), [dispatcher publication](https://github.com/netbja/agent-bus-monitor/blob/674d06436/dispatch/history.go#L71-L98).
- A temporary Go test used a private Unix socket and temporary state directory. After deleteProjectNow removed the only service key with zero keys left, the test recreated that key. With no live reader, chatLoadCmd and chatEntryOf returned the synthetic archived reply from master to pilot.

## Limits / what would invalidate it

The test covered the deletion core and chat reader on one account. It did not exercise service management, backups, the keyboard or access by another user. Recheck after lifecycle isolation changes. A fresh project must ignore old archives while a restart of the same instance retains its history.
