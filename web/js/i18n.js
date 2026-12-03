// web/js/i18n.js
// The interface ships two languages. The dictionary is flat on purpose: a
// missing key must be visible as the key itself (or the English fallback),
// never as an empty string.

const en = {
  context: "context",
  estimated: "Estimated from transcript — no reporter installed",
  connecting: "Connecting…",
  daemon_down: "Daemon unavailable",
  no_sessions: "No sessions",
  only_orchestrator: "No sessions besides the orchestrator",
  background_task: "background task",

  // The controls that size the orchestrator column. "unfold" especially: when
  // the column is folded it is the only thing left on screen, and a button
  // reading "column_unfold" would be a column nobody can get back.
  column_drag: "drag to resize the column",
  column_fold: "fold the column away",
  column_unfold: "bring the column back",

  // The folded sessions column. Both of these are titles on a number that has
  // no room to explain itself: "6" alone could be anything, and the em dash
  // standing for "not known" could be read as "none" by someone who has not
  // seen the other state.
  folded_running: "sessions running",
  folded_unknown: "how many are running is not known — the panel is not connected",
  waiting: "Waiting",
  stalled: "Stalled",
  context_unknown: "no transcript yet",
  // Shown when the session's source never said whether a person is waiting. The
  // hint is the whole point of the pair: "unknown" alone would be read as a polite
  // way of saying no, and the difference between the two is what this marker is for.
  waiting_unknown: "not reported",
  waiting_unknown_hint: "this session's source does not report whether a person is waiting — which is not the same as nobody waiting",
  // Shown instead when the session has owed its next move -- a call that has not come
  // back, a result it has not acted on, a message it has not answered -- and said
  // nothing for longer than a working session does. waiting_in_call is followed by the
  // call's name, used only when the transcript shows that call. Both state what is
  // known and nothing more: a slow step and one that will never finish look the same.
  waiting_unanswered: "not answering",
  waiting_in_call: "silent inside",
  waiting_unanswered_hint: "this session owes its next move and has said nothing for longer than a working session does, so it has not been able to report whether a person is waiting. A slow step and one that will never finish look the same from outside",
  // A message sent to a session, which the daemon leaves in its detail. Signed as
  // incoming so that nobody reads a sender's words as the session's own reason.
  incoming: "Incoming",
  incoming_from: "Incoming from",
  open_card: "card",
  open_card_hint: "Open this session's card",
  silent_unmeasured: "not measured",
  waiting_count: "waiting for you",
  waiting_unknown_count: "some sessions do not or cannot report whether anyone is waiting — the number beside this mark counts only the ones that do",
  stalled_count: "stalled",
  limit_5h: "5h",
  limit_7d: "7d",
  limits_title: "Limits",
  limits_5h: "5 hours",
  limits_7d: "7 days",
  limits_updated: "updated",
  resets_in: "resets in",
  last_known: "last known",
  usage_down: "limits unavailable",
  usage_down_auth: "limits unavailable — sign-in needed",
  usage_down_rate_limited: "limits unavailable — rate limited, usually recovers on its own",
  offline: "disconnected",
  card_broken: "unreadable card",
  session_dead: "session is dead",

  // The three states a session can be in (web/js/lifecycle.js). A stopped
  // session is paused work: it comes back with its whole history, which is
  // why it is worded as a pause and not as an ending. A dead one cannot come
  // back, and the row says why — naming the directory that is gone is the
  // difference between knowing what happened and guessing.
  stopped_group: "Stopped",
  stopped_badge: "Stopped",
  // The button, what it promises, and what it says while it is keeping the
  // promise. resume_working is not decoration: the resume can take the better
  // part of a minute on a session with a long history, and a button that looks
  // untouched for that long reads as one that did nothing.
  resume: "Resume",
  resume_hint: "Bring this session back with its history",
  resume_working: "Resuming…",
  resume_failed: "could not resume",
  gone_group: "Cannot be resumed",
  // A card or a session the panel is writing or starting, shown before the
  // panel has answered (T-159): a write is a signed commit, a start seconds.
  card_saving: "saving…",
  card_starting: "starting a session…",
  card_creating: "creating…",
  card_slow: "the panel is slow to answer…",
  card_move_failed: "not moved",
  session_starting: "Starting",
  session_starting_slow: "taking longer than usual…",
  // The board's commits that failed after their writes were answered (T-161).
  commits_failed: "Board writes not committed",
  commits_retry: "Retry",
  commits_close: "Close",
  // T-178: the panel never removes the lock itself; this says how to.
  commits_lock_hint: "The board's git lock was left behind. If no git process is running (pgrep -l git shows none), the lock is stale: remove it by hand, then Retry:",
  gone_badge: "Gone",
  gone_no_cwd: "its working directory no longer exists",
  last_state: "last state",
  stopped_unknown: "stopped sessions are unknown — the job store could not be read",
  session_stopped: "session is stopped",
  pick_orchestrator: "pick the orchestrator session",
  session_not_listed: "session is not currently listed by the daemon",
  not_pinned: "not pinned",
  no_orchestrator_thread: "no session is pinned as the orchestrator — pick one above",
  orchestrator_pin_failed: "the change was not saved — a reload will undo it",
  // Said when the pin is set and the working order it stands for is not on
  // disk: the dropdown above moves the pin and writes nothing, and the file
  // can also be deleted after a real appointment wrote it. The path is
  // appended after a colon, the way orchestrator_pin_failed's own reason is.
  orchestrator_brief_missing: "this session is pinned as the orchestrator, but its working order is not on disk — run the wizard to write it",
  // Said when the pin is set and the file where its working order belongs was
  // not written by fleetdeck: the session reads it as its working order, and
  // the wizard refuses to replace it — so "run the wizard" alone would send
  // the operator into that refusal. The path is appended after a colon.
  orchestrator_brief_foreign: "this session is pinned as the orchestrator, but the file where its working order belongs was not written by fleetdeck, and the session will work by it — move the file aside, then run the wizard",

  // Card panel (web/js/card.js). Field names are deliberately absent: stage,
  // progress and session are frontmatter keys, they appear in the card file
  // exactly as written, and translating them would show the operator a word
  // they cannot type into a card. A dead session reuses session_dead above
  // rather than restating the same sentence under a second name.
  //
  // The card's number and the two things a person needs to know about it: that
  // it belongs to the card rather than to the session shown beside it, and,
  // when it is missing, that it is missing rather than mislaid. The words are
  // deliberate: an em dash or a blank space in place of a number reads as the
  // panel having lost it.
  card_number_hint: "the card's own number — this is the one to say out loud",
  card_no_number: "no number",
  card_no_number_hint: "this card has no number: it was created without the board's new_card.py script",

  card_close: "close",
  card_waiting: "waiting for the first snapshot",
  card_gone: "card is gone",
  card_parse_error: "this card does not parse, so its fields cannot be edited here",
  card_not_committed: "the change is in the card file and did not reach the git history",
  card_write_refused: "the change was refused and nothing was written",
  // The board's cross-field rules, by the code a refusal carries
  // (internal/board/write.go, card_refused_<code>). Each names the rule and
  // the way out. session_required is one sentence for every started stage:
  // the rule is one, and only a drop into the board's active column offers
  // the session the card is missing.
  card_refused_session_required:
    "the card has no session, and without one only the stage new is accepted. To start a session, drag the card into the active column on the board.",
  card_refused_done_holds_progress_100: "at the stage done progress stays 100. Change the stage first, then progress.",
  // The repo rules (board.NormalizeRepo, board.RepoDir): a folder from ~, or
  // empty for ~ itself.
  card_refused_repo_outside_home:
    "repo is a folder from the home directory, e.g. src/fleetdeck, or empty to work in ~ itself.",
  card_refused_repo_not_a_directory:
    "there is no such folder in the home directory. Give a folder from ~, e.g. src/fleetdeck, or leave repo empty to work in ~ itself.",
  // What an empty repo field on a card says: a card with no repo is worked in ~.
  card_repo_home: "~ (home directory)",
  backlinks: "linked from",
  // A card's documents (web/js/card.js) and, the other way, the cards a
  // document belongs to (web/js/doccards.js).
  card_docs: "documents",
  // A [[link]] that opens nothing, in the card's documents and as its title
  // in the body.
  card_doc_missing: "opens nothing: no card or document has this name, or two documents share it",
  // A card's tabs (web/js/cardtabs.js): the card itself, then its documents,
  // each with the state of the session that wrote it (web/js/docauthor.js).
  card_tab_card: "Card",
  card_tabs_more: "{n} more",
  // A document's tab: who wrote it, and where the panel learnt that -- the
  // document's own frontmatter, or the card it is opened from.
  card_doc_author: "written by {short}",
  card_doc_author_from_document: "from the document",
  card_doc_author_from_card: "from the card",
  card_doc_loading: "Loading the document…",
  card_doc_failed: "the document could not be read",
  // Where a card keeps the session that wrote its open document
  // (web/js/carddock.js): below the document or beside it, open or folded to a
  // handle. The states are short, after the session's id on the handle.
  dock_open: "Open",
  dock_close: "Fold",
  dock_bottom: "the session below the document",
  dock_right: "the session beside the document",
  dock_right_no_room: "no room beside the document: the sheet is too narrow",
  dock_state_orchestrator: "the orchestrator",
  dock_state_unknown: "not known to the panel",
  dock_state_dead: "gone",
  dock_state_stopped: "stopped",
  dock_state_stalled: "stalled",
  dock_state_waiting: "waiting for an answer",
  dock_state_working: "working",
  session_state_idle: "idle",
  session_state_starting: "starting",
  dock_resume: "Bring it back",
  dock_resuming: "Coming back…",
  dock_stopped_note: "The session comes back where it was, with its whole history. A question it was stopped on is not still waiting: it asks again, or asks in words.",
  dock_gone: "This session is gone: there is no one to answer here.",
  dock_write_orchestrator: "Write to the orchestrator",
  dock_to_orchestrator: "To the orchestrator",
  author_state_orchestrator: "written by the orchestrator",
  author_state_unknown: "its session is not known to the panel",
  author_state_dead: "its session is gone",
  author_state_stopped: "its session is stopped",
  author_state_stalled: "its session is stalled",
  author_state_waiting: "its session is waiting for an answer",
  author_state_working: "its session is working",
  doc_cards: "cards",
  reader_close: "close the document",

  // Centre-column sections (web/js/sections.js) and the documentation section
  // (web/js/docs.js). The two failure keys stay separate because they are
  // separate facts: the list failing means there is no documentation to browse,
  // while one document failing to open says nothing about the others. Both are
  // prefixes to the server's own sentence, which names the directory or the rule
  // — the detail an operator acts on — and is never reworded here.
  tab_board: "Board",
  tab_docs: "Docs",
  tab_settings: "Settings",
  set_nav_executors: "Executors",
  set_nav_notify: "Notifications",
  set_nav_panel: "Panel",
  set_nav_look: "Appearance",
  set_exec_hint: "Which agents take cards and with which models. Applies to the next session started.",
  set_connected: "Connected",
  set_claude_required: "needed by the orchestrator, cannot be switched off",
  set_not_found: "Not found",
  set_codex_off: "Off",
  set_model: "Model",
  set_model_default: "(default)",
  set_model_other: "Other…",
  set_model_other_label: "Model name",
  set_model_codex_default: "Codex default",
  set_effort: "Effort",
  set_effort_auto: "Auto",
  set_effort_codex_hint: "Levels are the ones the model declares.",
  set_permissions: "Permissions",
  set_sandbox: "Sandbox",
  set_sandbox_hint: "The worker's commands run in Claude Code's sandbox.",
  set_approvals: "Action approvals",
  set_appr_read: "Read only",
  set_appr_auto: "Auto",
  set_appr_full: "Full access",
  set_appr_read_hint: "Reads the workspace; asks before any change.",
  set_appr_auto_hint: "Writes in the worktree itself, asks outside it.",
  set_appr_full_hint: "Writes anywhere and never asks.",
  set_appr_codex_hint: "Codex's own configuration decides.",
  set_profile: "Profile",
  set_profile_none: "none",
  set_default_exec: "Default executor",
  set_default_exec_hint: "The new card form picks it; a card can change it.",
  set_notify_waiting: "A session waits for you",
  set_notify_waiting_hint: "A question, a permission or a choice.",
  set_notify_failed: "A session failed",
  set_notify_blocked: "A card is blocked",
  set_notify_silent: "A session is silent",
  set_notify_silent_hint: "Working, but writing nothing for longer than the threshold.",
  set_threshold: "Threshold",
  set_usage: "Claude limits",
  set_usage_hint: "Ask Claude Code for the 5-hour and weekly windows' use.",
  set_port: "Port",
  set_port_hint: "The panel's address in a browser: 127.0.0.1:port.",
  set_poll: "Daemon polling",
  set_poll_hint: "How often the panel asks the Claude daemon about sessions.",
  set_advanced: "Advanced: Claude command, settings directory, statusline",
  set_agent_command: "Claude command, one argument per line",
  set_agent_dir: "Claude settings directory",
  set_statusline_wrap: "Statusline wrap",
  set_statusline_limits: "Statusline rate limits file",
  set_restart: "after a restart",
  set_theme: "Theme",
  set_theme_hint: "“Auto” follows the system.",
  set_theme_auto: "Auto",
  set_theme_light: "Light",
  set_theme_dark: "Dark",
  set_font: "Terminal font",
  set_font_hint: "One size for every terminal; ⌘+ and ⌘− in a terminal change it too.",
  set_font_smaller: "Smaller",
  set_font_bigger: "Bigger",
  set_font_reset: "Reset to",
  set_accent: "Accent",
  set_accent_hint: "Buttons, focus, working sessions and the planned zone. Waiting, broken and done keep their own colours.",
  accent_indigo: "Indigo",
  accent_blue: "Blue",
  accent_teal: "Teal",
  accent_violet: "Violet",
  accent_rose: "Rose",
  accent_graphite: "Graphite",
  set_language: "Language",
  set_language_hint: "The interface's language. Every open window reloads into it.",
  set_language_auto: "System",
  set_glass: "Glass",
  set_glass_hint: "“Opaque” is for when glass gets in the way of reading; it turns on by itself when the system reduces transparency.",
  set_glass_full: "Full",
  set_glass_reduced: "Reduced",
  set_glass_opaque: "Opaque",
  set_term_bg: "Terminal background",
  set_term_bg_hint: "Terminals are always opaque: glass under text gets in the way of reading.",
  set_term_bg_theme: "Like the theme",
  set_term_bg_dark: "Always dark",
  set_saved_note: "Saved to the panel's config.yaml at once; the file's comments stay where they are.",
  set_loading: "Loading the settings…",
  set_error: "Not saved:",
  set_load_error: "The settings could not be read:",
  new_card: "+ card",
  board_find: "Find card",
  new_card_title: "Card title",
  new_card_zone: "Urgency",
  new_card_executor: "Executor",
  request_command: "Codex asks to run",
  request_file_change: "Codex asks to change files",
  request_cwd: "in",
  request_grant_root: "write access to",
  request_reason: "why",
  request_accept: "Allow once",
  request_decline: "Decline",
  request_cancel: "Decline and stop the turn",
  request_question: "Codex asks",
  request_in_terminal: "Codex waits for an answer the panel cannot give; answer it in the terminal",
  executor_claude: "Claude Code",
  executor_codex: "Codex",
  new_card_repo: "Repository from ~, e.g. src/fleetdeck",
  new_card_desc: "What to do and why (optional)",
  new_card_pick: "Choose…",
  new_card_pick_prompt: "Choose the card's repository",
  new_card_pick_trust: "If no agent has run in this folder yet, start one there first and accept the trust prompt: Claude Code does not start a worker in a folder it does not trust",
  new_card_attach: "Attach…",
  new_card_detach: "Remove",
  // The zone's four values, worded rather than named by the schema's
  // identifiers: the identifiers were read as stages the board had no
  // column for.
  zone_urgent: "Urgent",
  zone_unplanned: "Unplanned",
  zone_planned: "Planned",
  zone_niceToHave: "Nice to have",
  new_card_create: "Create",
  new_card_cancel: "Cancel",
  new_card_heading: "New card",
  limits_kind_both: "5 h and a week",
  limits_kind_week: "a week only",
  limits_kind_5h: "5 h only",
  limits_kind_balance: "API key",
  limits_busiest_first: "busiest first",
  limits_balance: "Balance",
  limits_balance_of: "of",
  limits_spent_today: "today",
  limits_no_reset: "no reset",
  limits_sources: "Sources…",
  set_usage_labels: "Subscriptions",
  set_usage_labels_hint: "How each model's subscription is named in the limits menu; an empty field shows no name.",
  set_usage_label_claude: "e.g. Max plan",
  set_usage_label_codex: "e.g. ChatGPT Pro",
  new_card_title_caption: "Title",
  card_field_stage: "Stage",
  find_label: "Find in the document",
  find_placeholder: "Find",
  find_prev: "Previous (Shift+Enter)",
  find_next: "Next (Enter)",
  find_close: "Close (Esc)",
  find_count: "{n} of {total}",
  docs_filter: "Filter by title",
  docs_by_task: "By task",
  docs_by_date: "By date",
  docs_newest: "Newest",
  docs_oldest: "Oldest",
  docs_newest_hint: "Newest first — press for oldest first",
  docs_oldest_hint: "Oldest first — press for newest first",
  docs_sort: "Sort",
  docs_no_task: "No task",
  docs_reveal: "Show in Finder",
  card_field_progress: "Progress",
  card_field_repo: "Repository",
  new_card_desc_caption: "Description",
  new_card_repo_caption: "Repository",
  new_card_footnote: "The card lands in new; moving it to active starts its session.",
  new_card_title_required: "A card needs a title",
  new_card_not_committed: "Card created, but not recorded in the board's git history",

  // Dragging a card between the board's columns. move_held is the question
  // asked before a card an agent is keeping is moved by hand: the card is the
  // operator's to move, but the agent goes on writing the file it thinks it
  // keeps, so the move is said out loud rather than done quietly.
  move_held_title: "This card is being kept by its session",
  move_held_ask: "After it was started the card is the agent's to write, and it goes on writing the one it thinks it keeps. Move it anyway? Session",
  move_held_go: "Move it",
  move_cancel: "Leave it",
  move_close: "Close",
  move_refused_title: "The card did not move",
  // Accepting a card, which puts its session out. The question is asked on the
  // drag and not in the open card's select: a drag is where a slip of the mouse
  // lands somewhere nobody meant.
  move_done_title: "Accepting this card puts its session out",
  move_done_ask:
    "What the session said goes into the board's archive, its pin is dropped, and then it is stopped — it keeps its history and can be brought back. Session",
  move_done_go: "Accept and tidy away",
  move_after_title: "The card moved, and not everything around it did",
  // The close button of every dialog (web/js/dialog.js), for a screen reader:
  // on screen it is a ×.
  dialog_close: "Close",
  // A card with no session dropped into active. The board takes no started
  // stage while the session field is empty, so what is offered is the session
  // rather than a refusal.
  start_session_title: "Start a session for this card",
  start_session_ask: "The session comes up with no prompt, its short id is written into the card, and the task is sent after that.",
  start_session_go: "Start it",
  start_session_none: "This panel starts no sessions, so it cannot start one for this card: hand the card to a session from the orchestrator.",
  start_session_failed: "The session was not handed the card",
  setup_title: "Set up fleetdeck",
  setup_intro: "Choose the folder fleetdeck keeps its board and documentation in. It creates two folders inside it:",
  setup_board: "board — an empty board: a git repository with the board's README, archive and card validator (the validator needs python3)",
  setup_docs: "docs — documentation, shown in the Docs tab",
  setup_outside:
    "Outside that folder it writes ~/.config/fleetdeck/config.yaml, adds the folder to permissions.additionalDirectories in ~/.claude/settings.json so Claude Code sessions can write their cards, and points Claude Code's status line at fleetdeck-status unless you already have a status line of your own.",
  setup_path: "Workspace folder",
  setup_choose: "Choose…",
  setup_choose_message: "Choose the folder to make the fleetdeck workspace in. A folder named fleetdeck is created inside it.",
  setup_choose_prompt: "Choose",
  setup_create: "Create",
  setup_path_required: "Name a folder",
  setup_skipped: "skipped",
  setup_opening: "Done. Opening the panel…",
  setup_failed: "The board could not be made. Choose another folder, or fix what is named above.",
  setup_no_handover: "The panel did not take over. Reload this page.",

  // The orchestrator step of the same page (web/js/setup.js). The wizard_warn_*
  // lines are the card's point: appointing an existing session adds to a
  // conversation that already has its own history and its own task, and the
  // person reads that before the button, not after it.
  wizard_setup_done: "The folder is made:",
  wizard_title: "The orchestrator",
  wizard_intro:
    "The orchestrator is the Claude Code session you run the fleet through: it sets other sessions their tasks, takes their work in and keeps the board. To make a session the orchestrator, fleetdeck writes the orchestrator's working order into a file and sends the session one message telling it to read that file. The message is the same whichever session you choose.",
  wizard_message: "The message:",
  wizard_brief: "The working order is written to",
  wizard_brief_show: "Show it as the session will read it",
  wizard_new_title: "A new session",
  wizard_new_text: "fleetdeck starts a background session named «{name}» in {path}. It has no history of its own: the working order is the first thing it reads.",
  wizard_new_button: "Start a session and send it the message",
  wizard_new_unavailable: "This panel does not start sessions: it is a test stand given no claude of its own. Choose an existing session.",
  wizard_existing_title: "An existing session",
  wizard_existing_text: "Choose a session to read what appointing it means for the work it is doing.",
  wizard_no_sessions: "No sessions are running.",
  wizard_daemon_down: "The sessions cannot be listed: {detail}",
  wizard_current: "the orchestrator now",
  wizard_waiting_for_you: "waiting for your answer",
  wizard_context: "context {n}% full",
  wizard_doing_unknown: "the daemon does not say what it is doing",
  wizard_warn_title: "You are adding to a conversation that is already under way.",
  wizard_warn_lead: "«{name}» has a history and a task of its own — right now: {doing}. The message goes onto the end of that conversation, as if you had typed it yourself:",
  wizard_warn_kept: "its history and the work it has done stay where they are: fleetdeck erases nothing and restarts nothing;",
  wizard_warn_context: "the working order takes up part of its context, and from then on it carries its own task and the fleet together — one can get in the way of the other;",
  wizard_warn_context_now: "its context is {n}% full now;",
  wizard_warn_busy: "if it is working right now, it reads the message once it finishes the step it is on; if it is waiting for your answer, answer it first — while a question is on its screen the message may not go in;",
  wizard_warn_final: "it cannot be taken back: the message stays in its history even if you later make another session the orchestrator.",
  wizard_warn_replaces: "«{old}» is the orchestrator now. Appointed, the session you chose takes its place in the orchestrator column; the message «{old}» was sent before stays in its history.",
  wizard_warn_again: "This session is the orchestrator already. Appointing it again sends it the same message once more — after its context was compacted, for instance.",
  wizard_appoint_button: "Add the message to «{name}»",
  wizard_skip: "Skip — appoint one later",
  wizard_rerun_hint: "The wizard can be run again from the orchestrator column.",
  wizard_working: "Appointing…",
  wizard_starting: "Starting the session — this can take up to a minute…",
  wizard_done: "Done: the session has its message and is pinned to the orchestrator column.",
  wizard_failed: "No orchestrator was appointed. What stopped it is named above; nothing after that step was done.",
  wizard_open: "Open the panel",
  orchestrator_wizard: "wizard…",
  orchestrator_wizard_hint: "Appoint the orchestrator: send a session the working order and pin it here",
  pick_doc: "pick a document",
  doc_opening: "opening…",
  docs_empty: "no documents in the configured directories",
  docs_list_failed: "the documentation could not be listed",
  doc_open_failed: "this document could not be opened",
  // Session panel (web/js/session.js). close_session is its own key rather than
  // card_close above: the two buttons close different things, and a single key
  // shared between them would tie one panel's wording to the other's.
  // Says where a press lands, not what the key is called: the glyph on the
  // button already says Esc or ↓, and what no glyph can say is that the press
  // happens in a Claude Code session running elsewhere, where nothing undoes
  // it. The operator read the bare row as window controls for this panel.
  keys_to_session: "these keys are pressed in the live session:",
  close_session: "close",
  terminal_missing: "the terminal library did not load",
  // The cards the session has worked on, in a row above its terminal. "none" is
  // a sentence rather than an empty row, because an empty row reads as a history
  // that failed to load.
  session_cards: "cards this session worked on:",
  session_cards_none: "none — this session has not taken a card",
  session_cards_loading: "reading the board…",
  session_cards_failed: "the cards could not be read",
  session_card_archived: "archived",
  // The key under the terminal that opens the session's whole conversation.
  key_transcript: "transcript",
  key_transcript_hint: "Ctrl+O: the session's whole conversation, including what has scrolled off the screen — press again to come back",

  // The live terminal (web/js/liveterminal.js), in the session panel and in the
  // orchestrator column. Each ending is named apart, because each asks something
  // different of the operator: wait, look elsewhere, fix the key, start the
  // daemon, or simply open the session again. The column reconnects by itself
  // and has nothing to reopen, so what it says while it tries again ends in
  // terminal_reconnecting instead of in that advice.
  terminal_not_connected: "the terminal is not connected yet",
  terminal_read_only: "this terminal only shows the session: the control key is unavailable, so typing is off",
  terminal_not_fitted: "the terminal could not measure this pane, so it is drawn at its default size — and the session runs at that size too",
  terminal_session_ended: "the session has ended",
  terminal_kicked: "the session was opened in another window",
  terminal_stream_dropped: "the daemon closed this terminal's connection, but the session is still running — reopen the session to reconnect",
  terminal_stream_unexplained: "the terminal stream ended and the daemon could not say whether the session is still running — reopen the session to find out",
  terminal_token_refused: "the panel did not accept this terminal's token — reopen the session to try again",
  terminal_token_unavailable: "the terminal could not get its token from the panel",
  terminal_no_session: "there is no such session any more",
  terminal_key_refused: "the daemon refused the control key",
  terminal_daemon_unavailable: "the daemon is not running",
  terminal_connection_lost: "the terminal connection was lost — reopen the session to reconnect",
  terminal_reconnecting: "reconnecting by itself…",
  terminal_link_lost: "the terminal lost its connection",
  terminal_token_stale: "the panel did not accept this terminal's token",
  // The size shown over a terminal whose type changed size: "13 px · session
  // 76 × 25". It names the session because that is what changed for everyone
  // watching it, not only the picture here.
  terminal_font_session: "session",
  terminal_font_limit: "the limit",
  // The font buttons (web/js/fontcontrols.js). Each names the key that does
  // the same, so the buttons also teach the keys.
  terminal_font_smaller: "smaller type (⌘−)",
  terminal_font_bigger: "bigger type (⌘+)",
  terminal_font_reset: "back to 12 px (⌘0)",

  // The session list's own header (web/js/sessions.js) and the theme
  // override (web/js/theme.js's button, rendered by header.js). "auto" is
  // the no-override state — the panel follows the system theme.
  sessions_title: "Sessions",
  sessions_live: "live",
  // --- fleets (web/js/fleet.js, header.js's switcher, sessions.js's groups) ---
  fleet_switch: "fleets",
  fleet_none: "No fleet",
  fleet_sessions: "sessions",
  fleet_waiting: "waiting",
  // The menu that replaced the row of fleet buttons. It is shown with one
  // fleet too, because a row that appears only at two fleets is a second
  // fleet nobody can find out about.
  fleet_menu: "fleet",
  fleet_menu_all: "All fleets",
  fleet_menu_new: "Start a fleet…",
  // --- end of fleets ---

  // The start page (web/js/start.js): the screen the application opens on,
  // where a fleet is chosen or a new one is made. start_new_text says what
  // making one does and what it does not do — nothing already running is
  // touched — and it is above the button, not after it.
  start_intro: "Choose a fleet, or start a new one.",
  start_last: "you were here last time",
  start_footer: "A fleet has a board, documentation and an orchestrator of its own. The machine's sessions are visible from every fleet.",
  start_new: "Start a fleet",
  // Deleting a listed fleet from the start page. What it removes is said in
  // the question, because none of it comes back.
  start_delete: "Delete fleet",
  start_delete_title: "Delete the fleet",
  start_delete_confirm:
    "Fleet {fleet}: its running sessions are stopped, it leaves the configuration, and its folder — the board and the documentation inside it — is removed from the disk. Documentation configured outside that folder stays.",
  start_delete_cancel: "Cancel",
  start_deleted: "The fleet is deleted.",
  start_deleted_kept: "The fleet is deleted. Left on the disk, outside its folder:",
  start_new_title: "A new fleet",
  start_new_text:
    "fleetdeck makes the folder with a board and documentation in it, the same two the first run makes, adds the fleet to the configuration and serves it at once — nothing that is running now is touched.",
  start_new_name: "Name",
  start_new_path: "Folder",
  // What is written outside the folder being chosen, said before the button
  // rather than found in the report after it — the wizard says the same thing
  // in setup_outside, and making a fleet writes in the same two places.
  start_new_outside:
    "Outside that folder the fleet goes into ~/.config/fleetdeck/config.yaml and the folder into permissions.additionalDirectories in ~/.claude/settings.json, so Claude Code sessions can write their cards. Both are added to what is there: your settings stay, only the indent and key order can change.",
  start_new_create: "Create the fleet",
  start_new_cancel: "Cancel",
  start_name_required: "Name the fleet",
  start_new_unavailable: "This panel does not make fleets: it is a test stand.",
  start_made: "The fleet is made. Open it from the list.",
  start_failed: "The fleet was not made. What stopped it is named above; nothing after that step was done.",
  // A refusal at the last step, the running panel taking the fleet in: the
  // folder and the configuration line are made by then, so start_failed would
  // say two untrue things.
  start_not_served: "The fleet is in the configuration and its folder is made, but this panel cannot serve it: what stopped it is named above. Restart the panel to pick it up.",
  start_offline: "The panel is not answering.",

  // The operator's own name for a session (web/js/orchestrator.js's picker
  // and pinned title, web/js/sessions.js's row) — edited in place, not
  // through a dialog.
  edit_label: "edit the name",
  label_save_failed: "the name was not saved",

  build_stale: "The panel has been updated; this page has not.",
  build_reload: "Reload",
  build_stale_waiting: "The panel has been updated. This page will reload by itself once the text you are typing is sent.",
  build_reload_now: "Reload now",
  build_reload_failed: "Reloading did not help: the window got the previous page again. Quit the window with Cmd+Q and open it again.",
  update_button: "Update",
  update_confirm_unsent: "There is unsent text — update anyway?",
  update_step_press: "Starting…",
  update_step_check: "Checking for a new version…",
  update_step_build: "Building {rev}…",
  update_step_download: "Downloading {version}…",
  update_step_verify: "Checking who signed it…",
  update_step_handover: "Starting the new version…",
  update_step_alive: "The new window is up…",
  update_step_panel: "The new panel answers…",
  update_step_swapped: "Putting the new version in place…",
  update_elapsed: "{n} s",
  update_done: "Updated to {rev}",
  update_current: "Already up to date ({rev})",
  update_available: "{version} is available",
  update_busy: "An update is already running",
  // Check for Updates… in the app menu.
  update_checking: "Checking for updates…",
  update_latest: "Nothing newer: {version} is the latest",
  update_check_failed: "Could not check for updates: {detail}",
  update_check_failed_because: "Could not check for updates: {why} ({detail})",
  update_check_reason_offline: "GitHub could not be reached",
  update_check_reason_no_releases: "nothing has been released yet",
  update_failed: "Update failed: {detail}",
  update_failed_because: "{why} ({detail})",
  // Why this build cannot update itself at all.
  update_cannot_not_a_bundle: "This is not the fleetdeck app, so there is nothing to update. Install the app from a release.",
  update_cannot_built_here: "This app was built on this machine, so there is no release to update it to. Build it again from your checkout.",
  update_cannot_no_version: "This app reports no release version, so there is nothing to compare with what is published.",
  update_cannot_no_revision: "This app was built from a checkout without its commit written in, so it cannot tell a newer commit from its own. Build it again with make window-app.",
  update_cannot_staged: "This copy of the app runs from an update's staging folder, not from where the app is installed. Open the installed app to update it.",
  update_cannot_dev: "This is a dev build from a working tree, open beside the installed app. It does not update itself: build it again with make dev-app.",
  update_cannot_other: "This app cannot update itself.",
  // Why an update that was tried did not happen.
  update_reason_offline: "GitHub could not be reached",
  update_reason_no_releases: "there is no published release to update to",
  update_reason_no_room: "there is not enough room on the disk",
  update_reason_other: "the update did not go through",
  update_reason_seal_broken: "the downloaded app has been changed since it was signed, so it was not installed",
  update_reason_seal_not_developer_id: "the downloaded app is not signed with an Apple Developer ID, so it was not installed",
  update_reason_seal_wrong_team: "the downloaded app is signed by somebody else, so it was not installed",
  update_reason_seal_no_hardened_runtime: "the downloaded app is not signed the way a release is, so it was not installed",
  update_reason_seal_no_timestamp: "the downloaded app is not signed the way a release is, so it was not installed",
  update_reason_seal_not_notarized: "Apple has not notarized the downloaded app, so it was not installed",
  build_version: "version",
  build_commit: "commit",
  build_modified: "modified tree",
  build_commit_time: "commit made",
  build_built_at: "built",
  build_executable: "binary",

  // The review overlay. The state words sit next to a comment that is no
  // longer on the line it was left on, and each says which of the three things
  // happened, because "outdated" alone would not tell the operator whether to
  // look for the code or accept it is gone.
  review_open: "review",
  review_title: "Review",
  review_back: "card",
  review_close: "close the review",
  review_send: "send to the session",
  review_sent: "sent to the session",
  review_not_delivered: "not delivered:",
  review_send_failed: "not sent",
  review_load_failed: "the review could not be read",
  review_write_failed: "not saved",
  review_base: "against",
  review_uncommitted: "not committed:",
  review_commit_hint: "review works on committed code: the session has to commit its changes for them to appear here and take comments",
  review_no_commits: "the branch has no commits on top of its base",
  review_cancel: "cancel",
  review_expand_step: "{n} more lines",
  review_expand_all: "show all {n} lines",
  review_expand_failed: "the lines could not be read",
  review_binary: "binary file",
  review_truncated: "too large to show",
  review_detached: "comments not on a line shown here",
  review_comment_line: "comment on this line",
  review_add: "add",
  review_draft: "draft",
  review_round: "round",
  review_resolved: "resolved",
  review_resolve: "resolve",
  review_reopen: "reopen",
  review_delete: "delete",
  review_edit: "edit",
  review_save: "save",
  review_reply: "reply",
  review_state_changed: "the code under this comment was changed",
  review_state_deleted: "the code under this comment was deleted",
  review_state_file_gone: "the file is gone",
  review_state_unavailable: "the version it was left on is no longer in the repository",
  review_reply_fixed: "fixed",
  review_reply_declined: "declined",
  review_reply_question: "question",
  review_reply_partial: "may still be being written",
  review_round_unanswered: "the agent has not answered round {n} yet",
  review_notify_again: "send the notification again",
  review_unsent_text: "not saved — your text; the code under it has moved",
};

const ru = {
  context: "контекст",
  estimated: "Оценено по транскрипту — репортер не установлен",
  connecting: "Подключение…",
  daemon_down: "Демон недоступен",
  no_sessions: "Нет сессий",
  only_orchestrator: "Кроме оркестратора сессий нет",
  background_task: "фоновая задача",

  column_drag: "потяните, чтобы изменить ширину колонки",
  column_fold: "свернуть колонку",
  column_unfold: "развернуть колонку",
  folded_running: "сессий в работе",
  folded_unknown: "сколько в работе — неизвестно, панель не на связи",
  waiting: "Ждёт",
  stalled: "Застряла",
  context_unknown: "транскрипта пока нет",
  waiting_unanswered: "не отвечает",
  waiting_in_call: "молчит внутри",
  waiting_unanswered_hint: "сессия должна сделать следующий шаг и молчит дольше, чем молчит работающая сессия, поэтому сказать, ждёт ли она человека, она не могла. Медленный шаг и шаг, который не завершится, снаружи выглядят одинаково",
  incoming: "Входящее",
  incoming_from: "Входящее от",
  open_card: "карточка",
  open_card_hint: "Открыть карточку этой сессии",
  silent_unmeasured: "не измерено",
  waiting_count: "ждут ответа",
  stalled_count: "остановились",
  limit_5h: "5ч",
  limit_7d: "7д",
  limits_title: "Лимиты",
  limits_5h: "5 часов",
  limits_7d: "7 дней",
  limits_updated: "обновлено",
  resets_in: "сброс через",
  last_known: "последнее известное",
  usage_down: "лимиты недоступны",
  usage_down_auth: "лимиты недоступны — нужен вход",
  usage_down_rate_limited: "лимиты недоступны — превышена частота запросов, обычно восстанавливается само",
  offline: "нет связи",
  card_broken: "карточка не разбирается",
  session_dead: "сессия мертва",

  stopped_group: "Остановлены",
  stopped_badge: "Остановлена",
  resume: "Поднять",
  resume_hint: "Вернуть сессию вместе с её историей",
  resume_working: "Поднимаю…",
  resume_failed: "не удалось поднять",
  gone_group: "Не поднять",
  card_saving: "сохраняется…",
  card_starting: "запускается сессия…",
  card_creating: "создаётся…",
  card_slow: "панель медлит с ответом…",
  card_move_failed: "не перенесена",
  session_starting: "Запускается",
  session_starting_slow: "дольше обычного…",
  commits_failed: "Записи доски не закоммичены",
  commits_retry: "Повторить",
  commits_close: "Закрыть",
  commits_lock_hint: "В доске остался lock git. Если процесса git нет (pgrep -l git ничего не показывает), lock устарел: удалите его руками и нажмите «Повторить»:",
  gone_badge: "Не поднять",
  gone_no_cwd: "рабочего каталога больше нет",
  last_state: "последнее состояние",
  stopped_unknown: "остановленные сессии неизвестны — каталог заданий не прочитан",
  session_stopped: "сессия остановлена",
  pick_orchestrator: "выберите сессию оркестратора",
  session_not_listed: "сессия сейчас не в списке демона",
  not_pinned: "не закреплено",
  no_orchestrator_thread: "оркестратор не закреплён — выберите его выше",
  orchestrator_pin_failed: "изменение не сохранено — после перезагрузки страницы оно исчезнет",
  orchestrator_brief_missing: "сессия закреплена оркестратором, но её порядка работы нет на диске — запустите мастер, чтобы он его записал",
  orchestrator_brief_foreign: "сессия закреплена оркестратором, но файл на месте её порядка работы записан не fleetdeck, и сессия будет работать по нему — уберите файл в сторону, затем запустите мастер",

  card_number_hint: "номер самой карточки — вслух называют его",
  card_no_number: "без номера",
  card_no_number_hint: "у этой карточки нет номера: её завели не через new_card.py",

  card_close: "закрыть",
  card_waiting: "ждём первый снимок",
  card_gone: "карточка исчезла",
  card_parse_error: "карточка не разбирается, править её поля отсюда нельзя",
  card_not_committed: "правка лежит в файле карточки и не попала в историю git",
  card_write_refused: "правка отклонена, ничего не записано",
  card_refused_session_required:
    "у карточки нет сессии, а без неё принимается только стадия new. Чтобы поднять сессию, перетащите карточку в колонку active на доске.",
  card_refused_done_holds_progress_100: "на стадии done progress остаётся 100. Сначала смените стадию, потом progress.",
  card_refused_repo_outside_home:
    "repo — это папка от домашнего каталога, например src/fleetdeck, или пусто, чтобы работать в самом ~.",
  card_refused_repo_not_a_directory:
    "такой папки в домашнем каталоге нет. Укажите папку от ~, например src/fleetdeck, или оставьте repo пустым, чтобы работать в самом ~.",
  card_repo_home: "~ (домашний каталог)",
  backlinks: "ссылаются сюда",
  card_docs: "документы",
  card_doc_missing: "не открывается: нет ни карточки, ни документа с таким именем, или документов с ним несколько",
  card_tab_card: "Карточка",
  card_tabs_more: "ещё {n}",
  card_doc_author: "написала {short}",
  card_doc_author_from_document: "из документа",
  card_doc_author_from_card: "из карточки",
  card_doc_loading: "Документ загружается…",
  card_doc_failed: "документ не прочитан",
  dock_open: "Открыть",
  dock_close: "Свернуть",
  dock_bottom: "сессия под документом",
  dock_right: "сессия рядом с документом",
  dock_right_no_room: "рядом с документом не помещается: лист слишком узкий",
  dock_state_orchestrator: "оркестратор",
  dock_state_unknown: "панель её не знает",
  dock_state_dead: "сессии нет",
  dock_state_stopped: "остановлена",
  dock_state_stalled: "встала",
  dock_state_waiting: "ждёт ответа",
  dock_state_working: "работает",
  session_state_idle: "простаивает",
  session_state_starting: "запускается",
  dock_resume: "Возобновить",
  dock_resuming: "Возвращается…",
  dock_stopped_note: "Сессия вернётся на месте, со всей историей. Вопрос, на котором её остановили, больше не висит: она задаст его заново или спросит словами.",
  dock_gone: "Этой сессии больше нет: отвечать здесь некому.",
  dock_write_orchestrator: "Написать оркестратору",
  dock_to_orchestrator: "К оркестратору",
  author_state_orchestrator: "написал оркестратор",
  author_state_unknown: "панель не знает его сессию",
  author_state_dead: "его сессии больше нет",
  author_state_stopped: "его сессия остановлена",
  author_state_stalled: "его сессия встала",
  author_state_waiting: "его сессия ждёт ответа",
  author_state_working: "его сессия работает",
  doc_cards: "карточки",
  reader_close: "закрыть документ",

  tab_board: "Доска",
  tab_docs: "Доки",
  tab_settings: "Настройки",
  set_nav_executors: "Исполнители",
  set_nav_notify: "Уведомления",
  set_nav_panel: "Панель",
  set_nav_look: "Оформление",
  set_exec_hint: "Какие агенты берут карточки в работу и с какими моделями. Применяется к следующей запущенной сессии.",
  set_connected: "Подключён",
  set_claude_required: "нужен оркестратору, не выключается",
  set_not_found: "Не найден",
  set_codex_off: "Выключен",
  set_model: "Модель",
  set_model_default: "(по умолчанию)",
  set_model_other: "Другая…",
  set_model_other_label: "Имя модели",
  set_model_codex_default: "по умолчанию Codex",
  set_effort: "Effort",
  set_effort_auto: "Авто",
  set_effort_codex_hint: "Уровни — те, что модель объявляет сама.",
  set_permissions: "Разрешения",
  set_sandbox: "Песочница",
  set_sandbox_hint: "Команды воркера идут в песочнице Claude Code.",
  set_approvals: "Подтверждения действий",
  set_appr_read: "Только чтение",
  set_appr_auto: "Авто",
  set_appr_full: "Полный доступ",
  set_appr_read_hint: "Только читает; на любое изменение спрашивает.",
  set_appr_auto_hint: "Пишет в рабочем дереве сам, за его пределами спрашивает.",
  set_appr_full_hint: "Пишет где угодно и не спрашивает.",
  set_appr_codex_hint: "Решают собственные настройки Codex.",
  set_profile: "Профиль",
  set_profile_none: "нет",
  set_default_exec: "Исполнитель по умолчанию",
  set_default_exec_hint: "Его выбирает форма новой карточки; в карточке можно сменить.",
  set_notify_waiting: "Сессия ждёт тебя",
  set_notify_waiting_hint: "Вопрос, разрешение или выбор.",
  set_notify_failed: "Сессия упала",
  set_notify_blocked: "Карточка в blocked",
  set_notify_silent: "Сессия молчит",
  set_notify_silent_hint: "Работает, но ничего не пишет дольше порога.",
  set_threshold: "Порог",
  set_usage: "Лимиты Claude",
  set_usage_hint: "Спрашивать у Claude Code расход 5-часового и недельного окна.",
  set_port: "Порт",
  set_port_hint: "Адрес панели в браузере: 127.0.0.1:порт.",
  set_poll: "Опрос демона",
  set_poll_hint: "Как часто панель спрашивает демон Claude о сессиях.",
  set_advanced: "Расширенные: команда Claude, каталог настроек, statusline",
  set_agent_command: "Команда Claude, по аргументу в строке",
  set_agent_dir: "Каталог настроек Claude",
  set_statusline_wrap: "Обёртка statusline",
  set_statusline_limits: "Файл лимитов statusline",
  set_restart: "после перезапуска",
  set_theme: "Тема",
  set_theme_hint: "«Авто» следует за системой.",
  set_theme_auto: "Авто",
  set_theme_light: "Светлая",
  set_theme_dark: "Тёмная",
  set_font: "Шрифт терминалов",
  set_font_hint: "Один размер для всех терминалов; ⌘+ и ⌘− в терминале меняют его же.",
  set_font_smaller: "Меньше",
  set_font_bigger: "Больше",
  set_font_reset: "Сбросить к",
  set_accent: "Акцент",
  set_accent_hint: "Цвет кнопок, фокуса, работающих сессий и плановой зоны. Сигналы «ждёт», «сломано» и «готово» от него не зависят.",
  accent_indigo: "Индиго",
  accent_blue: "Синий",
  accent_teal: "Бирюза",
  accent_violet: "Фиалка",
  accent_rose: "Роза",
  accent_graphite: "Графит",
  set_language: "Язык",
  set_language_hint: "Язык интерфейса. Все открытые окна перезагрузятся на нём.",
  set_language_auto: "Как в системе",
  set_glass: "Стекло",
  set_glass_hint: "«Без прозрачности» — когда стекло мешает читать; включается само, если в системе включено «Уменьшить прозрачность».",
  set_glass_full: "Полное",
  set_glass_reduced: "Сдержанное",
  set_glass_opaque: "Без прозрачности",
  set_term_bg: "Фон терминала",
  set_term_bg_hint: "Терминал всегда непрозрачный: стекло под текстом мешает читать.",
  set_term_bg_theme: "Как у темы",
  set_term_bg_dark: "Всегда тёмный",
  set_saved_note: "Сохраняется сразу в config.yaml панели, комментарии в файле остаются на месте.",
  set_loading: "Загружаю настройки…",
  set_error: "Не сохранено:",
  set_load_error: "Настройки не прочитались:",
  new_card: "+ карточка",
  board_find: "Найти карточку",
  new_card_title: "Заголовок карточки",
  new_card_zone: "Срочность",
  new_card_executor: "Исполнитель",
  request_command: "Codex просит выполнить",
  request_file_change: "Codex просит изменить файлы",
  request_cwd: "в каталоге",
  request_grant_root: "запись в",
  request_reason: "зачем",
  request_accept: "Разрешить один раз",
  request_decline: "Отклонить",
  request_cancel: "Отклонить и остановить ход",
  request_question: "Codex спрашивает",
  request_in_terminal: "Codex ждёт ответа, который панель дать не может; ответьте в терминале",
  executor_claude: "Claude Code",
  executor_codex: "Codex",
  new_card_repo: "Репозиторий от ~, например src/fleetdeck",
  new_card_desc: "Что сделать и зачем (необязательно)",
  new_card_pick: "Выбрать…",
  new_card_pick_prompt: "Выберите репозиторий карточки",
  new_card_pick_trust: "Если в этом каталоге ещё не запускали агента, сначала запусти его там и прими запрос о доверии: в недоверенном каталоге Claude Code исполнителя не запустит",
  new_card_attach: "Прикрепить…",
  new_card_detach: "Убрать",
  zone_urgent: "Срочная",
  zone_unplanned: "Внеплановая",
  zone_planned: "Плановая",
  zone_niceToHave: "Необязательная",
  new_card_create: "Создать",
  new_card_cancel: "Отмена",
  new_card_heading: "Новая карточка",
  limits_kind_both: "5 ч и неделя",
  limits_kind_week: "только неделя",
  limits_kind_5h: "только 5 часов",
  limits_kind_balance: "API-ключ",
  limits_busiest_first: "сначала самые занятые",
  limits_balance: "Баланс",
  limits_balance_of: "из",
  limits_spent_today: "сегодня",
  limits_no_reset: "без сброса",
  limits_sources: "Источники…",
  set_usage_labels: "Подписки",
  set_usage_labels_hint: "Как подписка каждой модели названа в меню лимитов; пустое поле — без подписи.",
  set_usage_label_claude: "например, подписка Max",
  set_usage_label_codex: "например, ChatGPT Pro",
  new_card_title_caption: "Название",
  card_field_stage: "Стадия",
  find_label: "Поиск по документу",
  find_placeholder: "Найти",
  find_prev: "Предыдущее (Shift+Enter)",
  find_next: "Следующее (Enter)",
  find_close: "Закрыть поиск (Esc)",
  find_count: "{n} из {total}",
  docs_filter: "Фильтр по названию",
  docs_by_task: "По задаче",
  docs_by_date: "По дате",
  docs_newest: "Новые",
  docs_oldest: "Старые",
  docs_newest_hint: "Новые сверху — нажмите, чтобы старые сверху",
  docs_oldest_hint: "Старые сверху — нажмите, чтобы новые сверху",
  docs_sort: "Сортировка",
  docs_no_task: "Без задачи",
  docs_reveal: "Показать в Finder",
  card_field_progress: "Прогресс",
  card_field_repo: "Репозиторий",
  new_card_desc_caption: "Описание",
  new_card_repo_caption: "Репозиторий",
  new_card_footnote: "Карточка встанет в new, сессию поднимет перенос в active.",
  new_card_title_required: "У карточки должен быть заголовок",
  new_card_not_committed: "Карточка создана, но не записана в историю git доски",

  move_held_title: "Карточку ведёт её сессия",
  move_held_ask: "После запуска карточку пишет агент, и он продолжит писать ту, которую считает своей. Всё равно переставить? Сессия",
  move_held_go: "Переставить",
  move_cancel: "Оставить",
  move_close: "Закрыть",
  move_refused_title: "Карточка не переехала",
  move_done_title: "Приёмка карточки погасит её сессию",
  move_done_ask:
    "Сказанное сессией уйдёт в архив доски, пин снимется, а потом сессия погаснет — история сохранится, сессию можно поднять снова. Сессия",
  move_done_go: "Принять и убрать",
  move_after_title: "Карточка переехала, но вокруг неё вышло не всё",
  dialog_close: "Закрыть",
  start_session_title: "Запустить сессию под карточку",
  start_session_ask: "Сессия поднимется без промпта, её short id будет записан в карточку, и только после этого уйдёт задача.",
  start_session_go: "Запустить",
  start_session_none: "Эта панель не запускает сессии, поэтому не может поднять сессию под карточку: передайте карточку сессии через оркестратора.",
  start_session_failed: "Сессия карточку не получила",
  setup_title: "Настройка fleetdeck",
  setup_intro: "Выберите папку, в которой fleetdeck будет держать доску и документацию. В ней появятся две папки:",
  setup_board: "board — пустая доска: git-репозиторий с README доски, архивом и валидатором карточек (валидатору нужен python3)",
  setup_docs: "docs — документация, её показывает вкладка «Доки»",
  setup_outside:
    "Вне этой папки будет записан ~/.config/fleetdeck/config.yaml, папка будет добавлена в permissions.additionalDirectories файла ~/.claude/settings.json, чтобы сессии Claude Code могли вести свои карточки, а статусная строка Claude Code будет направлена на fleetdeck-status, если у вас нет своей.",
  setup_path: "Папка для рабочего пространства",
  setup_choose: "Выбрать…",
  setup_choose_message: "Выберите папку, в которой создать рабочее пространство fleetdeck. Внутри неё появится папка fleetdeck.",
  setup_choose_prompt: "Выбрать",
  setup_create: "Создать",
  setup_path_required: "Укажите папку",
  setup_skipped: "пропущено",
  setup_opening: "Готово. Открываю панель…",
  setup_failed: "Доску создать не удалось. Выберите другую папку или устраните то, что названо выше.",
  setup_no_handover: "Панель не открылась. Перезагрузите страницу.",

  wizard_setup_done: "Папка создана:",
  wizard_title: "Оркестратор",
  wizard_intro:
    "Оркестратор — сессия Claude Code, через которую вы ведёте флот: она ставит задачи другим сессиям, принимает их работу и ведёт доску. Чтобы сессия стала оркестратором, fleetdeck запишет порядок работы оркестратора в файл и отправит сессии одно сообщение — прочитать этот файл. Сообщение одно и то же, какую бы сессию вы ни выбрали.",
  wizard_message: "Сообщение:",
  wizard_brief: "Порядок работы будет записан в",
  wizard_brief_show: "Показать его так, как его прочтёт сессия",
  wizard_new_title: "Новая сессия",
  wizard_new_text: "fleetdeck запустит фоновую сессию «{name}» в папке {path}. Своей истории у неё нет: порядок работы станет первым, что она прочтёт.",
  wizard_new_button: "Запустить сессию и отправить ей сообщение",
  wizard_new_unavailable: "Эта панель не запускает сессий: это тестовый стенд без своего claude. Выберите существующую сессию.",
  wizard_existing_title: "Существующая сессия",
  wizard_existing_text: "Выберите сессию — ниже будет сказано, что назначение значит для её работы.",
  wizard_no_sessions: "Запущенных сессий нет.",
  wizard_daemon_down: "Список сессий недоступен: {detail}",
  wizard_current: "сейчас оркестратор",
  wizard_waiting_for_you: "ждёт вашего ответа",
  wizard_context: "контекст занят на {n}%",
  wizard_doing_unknown: "чем она занята, демон не сообщает",
  wizard_warn_title: "Вы доливаете контекст в чужой разговор.",
  wizard_warn_lead: "У «{name}» своя история и своё дело — сейчас: {doing}. Сообщение встанет в конец этого разговора, как если бы вы напечатали его сами:",
  wizard_warn_kept: "прежняя история и сделанная работа останутся на месте: fleetdeck ничего не стирает и не перезапускает;",
  wizard_warn_context: "порядок работы займёт часть её контекста, и дальше она будет вести и своё дело, и флот — одно может мешать другому;",
  wizard_warn_context_now: "сейчас её контекст занят на {n}%;",
  wizard_warn_busy: "если она сейчас работает, то прочтёт сообщение, когда закончит текущий шаг; если ждёт вашего ответа — сначала ответьте ей: пока на её экране вопрос, сообщение может не пройти;",
  wizard_warn_final: "отменить нельзя: сообщение останется в её истории, даже если потом назначить оркестратором другую сессию.",
  wizard_warn_replaces: "Сейчас оркестратор — «{old}». После назначения её место в колонке оркестратора займёт выбранная сессия, а сообщение, отправленное ей раньше, останется в её истории.",
  wizard_warn_again: "Эта сессия уже оркестратор. Повторное назначение отправит ей то же сообщение ещё раз — например, после того как её контекст сжали.",
  wizard_appoint_button: "Долить сообщение в «{name}»",
  wizard_skip: "Пропустить — назначить позже",
  wizard_rerun_hint: "Мастер можно пройти снова из колонки оркестратора.",
  wizard_working: "Назначаю…",
  wizard_starting: "Запускаю сессию — это может занять до минуты…",
  wizard_done: "Готово: сессия получила сообщение и закреплена в колонке оркестратора.",
  wizard_failed: "Оркестратор не назначен. Что помешало — написано выше; шаги после него не выполнялись.",
  wizard_open: "Открыть панель",
  orchestrator_wizard: "мастер…",
  orchestrator_wizard_hint: "Назначить оркестратора: отправить сессии порядок работы и закрепить её здесь",
  pick_doc: "выберите документ",
  doc_opening: "открываем…",
  docs_empty: "в настроенных каталогах нет документов",
  docs_list_failed: "не удалось построить список документации",
  doc_open_failed: "не удалось открыть документ",
  keys_to_session: "эти клавиши нажимаются в живой сессии:",
  close_session: "закрыть",
  terminal_missing: "библиотека терминала не загрузилась",
  session_cards: "карточки сессии:",
  session_cards_none: "ни одной — сессия не брала карточек",
  session_cards_loading: "читаю доску…",
  session_cards_failed: "карточки прочитать не удалось",
  session_card_archived: "в архиве",
  key_transcript: "транскрипт",
  key_transcript_hint: "Ctrl+O: весь разговор сессии, включая то, что ушло за экран, — нажмите ещё раз, чтобы вернуться",

  terminal_not_connected: "терминал ещё не подключён",
  terminal_read_only: "этот терминал только показывает сессию: ключа управления нет, поэтому набор выключен",
  terminal_not_fitted: "терминал не смог измерить панель и нарисован в размере по умолчанию — в этом же размере теперь работает и сессия",
  terminal_session_ended: "сессия завершилась",
  terminal_kicked: "сессию открыли в другом окне",
  terminal_stream_dropped: "демон закрыл соединение этого терминала, но сессия продолжает работать — откройте сессию заново, чтобы переподключиться",
  terminal_stream_unexplained: "поток терминала закончился, и демон не смог сказать, работает ли сессия — откройте сессию заново, чтобы узнать",
  terminal_token_refused: "пульт не принял токен этого терминала — откройте сессию заново, чтобы попробовать ещё раз",
  terminal_token_unavailable: "терминал не смог получить свой токен у пульта",
  terminal_no_session: "такой сессии больше нет",
  terminal_key_refused: "демон отверг ключ управления",
  terminal_daemon_unavailable: "демон не запущен",
  terminal_connection_lost: "связь с терминалом потеряна — откройте сессию заново, чтобы переподключиться",
  terminal_reconnecting: "переподключаюсь сам…",
  terminal_link_lost: "терминал потерял связь",
  terminal_token_stale: "пульт не принял токен этого терминала",
  terminal_font_session: "сессия",
  terminal_font_limit: "предел",
  terminal_font_smaller: "шрифт мельче (⌘−)",
  terminal_font_bigger: "шрифт крупнее (⌘+)",
  terminal_font_reset: "вернуть 12 px (⌘0)",

  sessions_title: "Сессии",
  sessions_live: "живых",
  // --- fleets (web/js/fleet.js, header.js's switcher, sessions.js's groups) ---
  fleet_switch: "флоты",
  fleet_none: "Без флота",
  fleet_sessions: "сессий",
  fleet_waiting: "ждут ответа",
  fleet_menu: "флот",
  fleet_menu_all: "Все флоты",
  fleet_menu_new: "Завести флот…",
  // --- end of fleets ---

  start_intro: "Выберите флот или заведите новый.",
  start_last: "были здесь в прошлый раз",
  start_footer: "У флота своя доска, своя документация и свой оркестратор. Сессии машины видны из любого флота.",
  start_new: "Завести флот",
  start_delete: "Удалить флот",
  start_delete_title: "Удаление флота",
  start_delete_confirm:
    "Флот {fleet}: его работающие сессии будут остановлены, он уйдёт из настройки, а его папка — доска и документация внутри неё — будет удалена с диска. Документация, настроенная вне этой папки, останется.",
  start_delete_cancel: "Отмена",
  start_deleted: "Флот удалён.",
  start_deleted_kept: "Флот удалён. На диске осталось, вне его папки:",
  start_new_title: "Новый флот",
  start_new_text:
    "fleetdeck создаст папку, а в ней доску и документацию — те же две, что появляются при первом запуске, — допишет флот в настройку и сразу начнёт его показывать; на то, что работает сейчас, это не влияет.",
  start_new_name: "Имя",
  start_new_path: "Папка",
  start_new_outside:
    "Вне этой папки флот дописывается в ~/.config/fleetdeck/config.yaml, а папка — в permissions.additionalDirectories файла ~/.claude/settings.json, чтобы сессии Claude Code вели свои карточки. Обе записи добавляются к прежним: настройки остаются, смениться может отступ и порядок ключей.",
  start_new_create: "Создать флот",
  start_new_cancel: "Отмена",
  start_name_required: "Укажите имя флота",
  start_new_unavailable: "Эта панель не заводит флотов: это тестовый стенд.",
  start_made: "Флот заведён. Откройте его из списка.",
  start_failed: "Флот не заведён. Что помешало — написано выше; шаги после него не выполнялись.",
  start_not_served: "Флот записан в настройку и его папка создана, но эта панель не может его обслуживать: что помешало — написано выше. Перезапустите панель, чтобы она его подхватила.",
  start_offline: "Панель не отвечает.",

  edit_label: "изменить имя",
  label_save_failed: "имя не сохранено",

  build_stale: "Панель обновилась, а эта страница — нет.",
  build_reload: "Перезагрузить",
  build_stale_waiting: "Панель обновилась. Страница перезагрузится сама, как только набранный текст будет отправлен.",
  build_reload_now: "Перезагрузить сейчас",
  build_reload_failed: "Перезагрузка не помогла: окно снова получило прежнюю страницу. Закройте окно через Cmd+Q и откройте заново.",
  update_button: "Обновить",
  update_confirm_unsent: "Есть неотправленный текст — всё равно обновить?",
  update_step_press: "Начинаю…",
  update_step_check: "Проверяю, есть ли новая версия…",
  update_step_build: "Собираю {rev}…",
  update_step_download: "Скачиваю {version}…",
  update_step_verify: "Проверяю, кто это подписал…",
  update_step_handover: "Запускаю новую версию…",
  update_step_alive: "Новое окно открылось…",
  update_step_panel: "Новый пульт отвечает…",
  update_step_swapped: "Ставлю новую версию на место…",
  update_elapsed: "{n} с",
  update_done: "Обновлено до {rev}",
  update_current: "Уже последняя версия ({rev})",
  update_available: "Доступна {version}",
  update_busy: "Обновление уже идёт",
  // «Check for Updates…» в меню приложения.
  update_checking: "Проверяю обновления…",
  update_latest: "Новее нет: {version} — последняя",
  update_check_failed: "Не удалось проверить обновления: {detail}",
  update_check_failed_because: "Не удалось проверить обновления: {why} ({detail})",
  update_check_reason_offline: "не удалось достучаться до GitHub",
  update_check_reason_no_releases: "выпусков пока нет",
  update_failed: "Обновление не удалось: {detail}",
  update_failed_because: "{why} ({detail})",
  // Почему эта сборка не может обновить себя вообще.
  update_cannot_not_a_bundle: "Это не приложение fleetdeck, обновлять нечего. Установите приложение из выпуска.",
  update_cannot_built_here: "Это приложение собрано на этой машине, выпуска для него нет. Пересоберите его из своего клона.",
  update_cannot_no_version: "Приложение не сообщает версию выпуска, сравнивать не с чем.",
  update_cannot_no_revision: "Приложение собрано из клона без своего коммита, поэтому не может отличить новый коммит от своего. Пересоберите его через make window-app.",
  update_cannot_staged: "Эта копия приложения запущена из каталога обновления, а не оттуда, где приложение установлено. Откройте установленное приложение, чтобы обновить его.",
  update_cannot_dev: "Это dev-сборка из рабочего дерева, открытая рядом с установленным приложением. Сама она не обновляется: пересоберите её через make dev-app.",
  update_cannot_other: "Это приложение не может обновить себя.",
  // Почему обновление, которое попробовали, не состоялось.
  update_reason_offline: "не удалось достучаться до GitHub",
  update_reason_no_releases: "обновляться не на что: выпусков нет",
  update_reason_no_room: "на диске не хватает места",
  update_reason_other: "обновление не прошло",
  update_reason_seal_broken: "скачанное приложение изменили после подписи, оно не установлено",
  update_reason_seal_not_developer_id: "скачанное приложение не подписано Apple Developer ID, оно не установлено",
  update_reason_seal_wrong_team: "скачанное приложение подписал кто-то другой, оно не установлено",
  update_reason_seal_no_hardened_runtime: "скачанное приложение подписано не так, как подписывают выпуск, оно не установлено",
  update_reason_seal_no_timestamp: "скачанное приложение подписано не так, как подписывают выпуск, оно не установлено",
  update_reason_seal_not_notarized: "Apple не нотаризовала скачанное приложение, оно не установлено",
  build_version: "версия",
  build_commit: "коммит",
  build_modified: "изменённое дерево",
  build_commit_time: "коммит сделан",
  build_built_at: "собран",
  build_executable: "бинарь",

  review_open: "ревью",
  review_title: "Ревью",
  review_back: "карточка",
  review_close: "закрыть ревью",
  review_send: "отдать сессии",
  review_sent: "отдано сессии",
  review_not_delivered: "не доставлено:",
  review_send_failed: "не отдано",
  review_load_failed: "ревью не прочиталось",
  review_write_failed: "не сохранено",
  review_base: "против",
  review_uncommitted: "не закоммичено:",
  review_commit_hint: "ревью работает с закоммиченным кодом: чтобы изменения появились здесь и их можно было комментировать, сессия должна их закоммитить",
  review_no_commits: "в ветке нет коммитов поверх базы",
  review_cancel: "отмена",
  review_expand_step: "ещё строк: {n}",
  review_expand_all: "показать все строки: {n}",
  review_expand_failed: "строки не прочитались",
  review_binary: "бинарный файл",
  review_truncated: "слишком большой, не показан",
  review_detached: "замечания не на показанных строках",
  review_comment_line: "замечание к строке",
  review_add: "добавить",
  review_draft: "черновик",
  review_round: "раунд",
  review_resolved: "решено",
  review_resolve: "решить",
  review_reopen: "переоткрыть",
  review_delete: "удалить",
  review_edit: "править",
  review_save: "сохранить",
  review_reply: "ответить",
  review_state_changed: "код под замечанием изменён",
  review_state_deleted: "код под замечанием удалён",
  review_state_file_gone: "файла больше нет",
  review_state_unavailable: "версии, к которой оставлено замечание, в репозитории больше нет",
  review_reply_fixed: "исправлено",
  review_reply_declined: "отклонено",
  review_reply_question: "вопрос",
  review_reply_partial: "возможно, ещё дописывается",
  review_round_unanswered: "агент ещё не ответил на раунд {n}",
  review_notify_again: "отправить уведомление ещё раз",
  review_unsent_text: "не сохранено — ваш текст; код под ним сдвинулся",
};

// The language the page speaks, as a code the panel understands: what the
// orchestrator wizard asks the working order in, so the session reads it in the
// same language the person read the wizard in.
//
// The settings may choose it (ui.language); the choice is kept by the browser,
// so a page opens in it before its first snapshot. Without one the system's
// language decides. The words are taken once, at load: a page that has to
// speak another language reloads (followLanguage).
const LANGUAGE_KEY = "fleetdeck-language";
const LANGUAGES = new Set(["en", "ru"]);

function storedLanguage() {
  try {
    const kept = globalThis.localStorage?.getItem(LANGUAGE_KEY) ?? "";
    return LANGUAGES.has(kept) ? kept : "";
  } catch {
    return "";
  }
}

const loadedChoice = storedLanguage();

export const langCode = loadedChoice || ((navigator.language || "en").toLowerCase().startsWith("ru") ? "ru" : "en");

// followLanguage is a snapshot's ui.language reaching the page: a choice other
// than the one the page loaded with is kept and the page reloads into it. Each
// web view follows on its own snapshot, so every one of them changes.
export function followLanguage(choice, reload = () => globalThis.location?.reload()) {
  const next = LANGUAGES.has(choice) ? choice : "";
  if ((choice ?? "") !== next || next === loadedChoice) return;
  try {
    if (next) globalThis.localStorage?.setItem(LANGUAGE_KEY, next);
    else globalThis.localStorage?.removeItem(LANGUAGE_KEY);
  } catch {
    // Without storage the page cannot open in the choice; reloading would loop.
    return;
  }
  reload();
}

const lang = langCode === "ru" ? ru : en;

// A key with no entry renders as the key itself, never as an empty string: a
// missing entry has to be visible as a defect on screen, and a blank label looks
// like a deliberately empty one. web/tests/i18n.test.js reads the two objects
// above directly, because that fallback makes a key missing from `ru`
// indistinguishable through t() from one translated identically.
export function t(key) {
  return lang[key] ?? en[key] ?? key;
}

// reasonText is the sentence for a code the panel was sent, under
// "<prefix>_<code>", or "" when there is no code or no sentence for it — a
// newer panel's code, or a rule nobody foresaw — so the caller falls back to
// the words that came with the code instead of showing a bare key.
export function reasonText(prefix, code) {
  if (typeof code !== "string" || code === "") return "";
  const key = `${prefix}_${code}`;
  return lang[key] ?? en[key] ?? "";
}
