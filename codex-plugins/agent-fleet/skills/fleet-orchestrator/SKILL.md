---
name: fleet-orchestrator
description: Coordinate multiple native Codex subagents for independent, bounded work in the current session. Use when the user explicitly asks for subagents, delegation, parallel agents, or a fleet; or when applicable AGENTS.md instructions require delegation. Covers task splitting, spawn_agent, message and follow-up routing, waiting, interruption, evidence review, and optional Markdown task cards.
---

# Fleet Orchestrator

Use Codex's native collaboration tools. This workflow coordinates agents that live inside the current primary session; it does not create persistent daemon sessions.

Follow the user's request and every applicable `AGENTS.md`. Delegation does not expand authorization, permissions, or publication rights.

## Decide whether to delegate

Delegate only when the current session permits it and one of these conditions holds:

- the user explicitly requests subagents, delegation, parallel work, or a fleet;
- applicable instructions require subagents;
- multiple independent read-only questions can be answered in parallel and current instructions explicitly permit that delegation.

Do not spawn an agent for a tightly coupled step that the parent must immediately use before any other useful work can continue.

## Parent responsibilities

The primary agent remains accountable for the result:

1. Inspect the project and applicable instructions before splitting work.
2. Define non-overlapping, bounded questions.
3. Keep one writer unless the user or project instructions explicitly authorize multiple writers.
4. Review agent results as evidence; verify conclusions that determine implementation.
5. Perform edits, integration, validation, commits, pushes, and public communication in the primary session unless the governing instructions explicitly assign them elsewhere.
6. Return a complete answer to the user. Agent messages are not a substitute for the final response.

An empty search from a subagent does not prove absence.

## Split work

Good parallel tasks are independent:

- inspect separate subsystems;
- trace different execution paths;
- review different non-overlapping file groups;
- verify documentation and local behavior independently;
- summarize separate long logs or diffs.

Avoid parallel tasks that edit the same files, share a mutable process or port, change cluster state, switch branches, or depend on each other's unfinished conclusions.

## Spawn agents

Use `spawn_agent` with:

- a stable lowercase task name;
- an appropriate `agent_type`, preferring a narrow installed custom agent, then `explorer` for read-only codebase work, or `default` for other read-only work;
- only the context needed for the bounded task;
- an explicit expected result;
- ownership and mutation constraints;
- a reminder that other agents share the filesystem and must preserve unrelated changes.

Use full-history forks when the task depends on conversation context. Use a smaller fork or no history only when the prompt is self-contained. Do not override the model or reasoning effort unless the user, applicable instructions, or the task's custom agent requires it.

Respect the current concurrency limit. Keep one slot for the primary agent and spawn only as many agents as can do useful independent work.

Example task shape:

```text
Read-only exploration. Inspect <bounded paths> and answer <specific question>.
Do not edit files, start shared services, or perform external writes.
Return: conclusion, supporting file/symbol references, uncertainties, and the next check if evidence is incomplete.
```

## Coordinate

- Use `send_message` to add context to an agent that is already running.
- Use `followup_task` to give a completed or idle agent a related next question.
- Use `wait_agent` with a meaningful timeout instead of short polling loops.
- Use `list_agents` for an explicit status check when needed.
- Use `interrupt_agent` only when the task is obsolete, unsafe, overlapping, or the user cancels it.

Answer user steering or status questions promptly, then continue the original work unless the user changes or cancels the objective.

## Collect results

When agents finish:

1. Read every result.
2. Reconcile contradictions with targeted local evidence.
3. Ask a follow-up only when the missing fact changes the implementation or conclusion.
4. Integrate the work in the primary session.
5. Run the relevant validation after integration.

Do not present an agent's confidence as proof. Report material uncertainty.

## Persistent sessions and task cards

Fleetdeck owns persistent executor sessions and the operator's board. Native collaboration tools own bounded subagents inside this session. These are separate lifecycles: do not replace a Fleetdeck session ID with a native task name, or claim that `spawn_agent` created a persistent executor.

When a card is supplied, load `card-keeping`, read the entire card and maintain it as the operator's task record. Parent-only writes, operator-only done/100, and the card's field ownership apply. Use its existing validator; the bundled standalone native board has a different schema.

## Capability boundary

Native subagents do not outlive the parent session. Fleetdeck may manage persistent Codex sessions through its own supported executor and UI; discover those capabilities before claiming that a persistent operation is unsupported. Native `send_message`, `followup_task` and `interrupt_agent` apply only to agents exposed by this session's collaboration API. They do not attach, resume, pin or stop arbitrary Fleetdeck sessions. If no exposed tool supports a requested persistent action, state the exact missing operation and leave it to the operator; continue independent work.

## Conversation digest

For an authorized handoff or knowledge extraction from a native Codex rollout, read references/codex-digest.md. The bundled scripts/codex_digest.py extracts bounded conversation and reports coverage; it does not control sessions, summarize tool evidence or replace operator acceptance. Do not feed Codex rollouts to the older Claude-only transcript parser.
