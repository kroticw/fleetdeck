# Native Codex conversation digest

Resolve the exact native rollout path from the current runtime/thread identity. Do not guess from a stable Fleetdeck session key, select the first ambiguous prefix, or recursively include subagent histories. Preserve the original file.

From this plugin's installed root:

```bash
python3 scripts/codex_digest.py /absolute/path/to/rollout.jsonl
python3 scripts/codex_digest.py /absolute/path/to/rollout.jsonl --messages --include-commentary --max-messages 100 --max-message-chars 4000 --max-total-chars 40000
```

The first command prints statistics only. Use --messages only when reading the conversation is within the task. It prints to stdout and never writes a report or modifies the rollout. Review content before saving or exporting it; common-secret redaction is best-effort and cannot establish that arbitrary prose is safe to publish.

The parser accepts response_item messages and event_msg item_completed UserMessage/AgentMessage items. It pairs duplicate assistant IDs and nearby same-turn user copies across these surfaces; intentional repeated turns are retained. UI-only questions and options are retained. Assistant final_answer/final phases are included; commentary is opt-in. Unknown phases are counted and excluded rather than assumed public.

Tools, reasoning, developer/system messages, known injected AGENTS/environment inputs and subagent messages are excluded. Compaction records contribute boundary counters only: replacement history, encrypted content and retained context are not expanded. This is a conversation extract, not a complete technical audit.

Reading stops at the file size measured on open. Oversized records are drained in bounded chunks; malformed/scalar records are counted. Limits select the newest messages, with explicit omission/truncation counts and source line numbers. Default record limit is 1 MiB; increasing it changes the memory budget. Original text truncation is marked by the JSON truncated field, not a fabricated sentence. Unknown schema shapes and malformed input require inspecting coverage before claiming a complete digest.

After extraction, distinguish user corrections, verified decisions, proposals and unresolved questions. Compare durable knowledge with existing project instructions and skills, then update only authorized destinations. Do not turn historical permissions into current authority or close a Fleetdeck card from the digest alone.

This implementation was written for the observed native Codex schema; it does not reuse the Claude parser. Native event schemas may change, so retain failing fixtures when adapting new formats.
