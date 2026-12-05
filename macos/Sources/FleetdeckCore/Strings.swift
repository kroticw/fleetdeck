import Foundation

// The words the session list shows, in the panel's two languages, copied from
// web/js/i18n.js. A key with no Russian falls back to English, as t() does.
public struct Strings: Sendable {
    public let russian: Bool

    /// Russian when the snapshot says ru, English when it says en; otherwise
    /// the system's first preferred language decides.
    public init(language: String?, preferred: [String] = Locale.preferredLanguages) {
        switch language {
        case "ru": russian = true
        case "en": russian = false
        default: russian = preferred.first?.lowercased().hasPrefix("ru") ?? false
        }
    }

    public subscript(_ key: String) -> String {
        guard let pair = Strings.table[key] else { return key }
        return russian ? (pair.ru ?? pair.en) : pair.en
    }

    static let table: [String: (en: String, ru: String?)] = [
        "context": ("context", "контекст"),
        "estimated": ("Estimated from transcript — no reporter installed", "Оценено по транскрипту — репортер не установлен"),
        "connecting": ("Connecting…", "Подключение…"),
        "daemon_down": ("Daemon unavailable", "Демон недоступен"),
        "no_sessions": ("No sessions", "Нет сессий"),
        "only_orchestrator": ("No sessions besides the orchestrator", "Кроме оркестратора сессий нет"),
        "background_task": ("background task", "фоновая задача"),
        "column_fold": ("fold the column away", "свернуть колонку"),
        "column_unfold": ("bring the column back", "развернуть колонку"),
        "folded_running": ("sessions running", "сессий в работе"),
        "folded_unknown": ("how many are running is not known — the panel is not connected", "сколько в работе — неизвестно, панель не на связи"),
        "waiting": ("Waiting", "Ждёт"),
        "stalled": ("Stalled", "Застряла"),
        "context_unknown": ("no transcript yet", "транскрипта пока нет"),
        "silent_unmeasured": ("not measured", "не измерено"),
        "waiting_unanswered_hint": ("this session owes its next move and has said nothing for longer than a working session does, so it has not been able to report whether a person is waiting. A slow step and one that will never finish look the same from outside", "сессия должна сделать следующий шаг и молчит дольше, чем молчит работающая сессия, поэтому сказать, ждёт ли она человека, она не могла. Медленный шаг и шаг, который не завершится, снаружи выглядят одинаково"),
        "waiting_in_call": ("silent inside", "молчит внутри"),
        "waiting_unanswered": ("not answering", "не отвечает"),
        "waiting_unknown_hint": ("this session's source does not report whether a person is waiting — which is not the same as nobody waiting", nil),
        "waiting_unknown": ("not reported", nil),
        "session_starting": ("Starting", "Запускается"),
        "session_starting_slow": ("taking longer than usual…", "дольше обычного…"),
        "dock_state_waiting": ("waiting for an answer", "ждёт ответа"),
        "dock_state_stalled": ("stalled", "встала"),
        "session_state_starting": ("starting", "запускается"),
        "session_state_idle": ("idle", "простаивает"),
        "dock_state_working": ("working", "работает"),
        "open_card": ("card", "карточка"),
        "open_card_hint": ("Open this session's card", "Открыть карточку этой сессии"),
        "rename_hint": ("double-click or Enter to rename", "двойной клик или Enter — переименовать"),
        "stopped_badge": ("Stopped", "Остановлена"),
        "gone_badge": ("Gone", "Не поднять"),
        "last_state": ("last state", "последнее состояние"),
        "gone_no_cwd": ("its working directory no longer exists", "рабочего каталога больше нет"),
        "resume_working": ("Resuming…", "Поднимаю…"),
        "resume": ("Resume", "Поднять"),
        "resume_hint": ("Bring this session back with its history", "Вернуть сессию вместе с её историей"),
        "resume_failed": ("could not resume", "не удалось поднять"),
        "repo_none": ("No repository", "Без репозитория"),
        "repo_stopped": ("stopped", "остановлено"),
        "domain_add": ("Add a repository to the domain", "Добавить репозиторий в домен"),
        "fleet_waiting": ("waiting", "ждут ответа"),
        "fleet_sessions": ("sessions", "сессий"),
        "sessions_title": ("Sessions", "Сессии"),
        "sessions_live": ("live", "живых"),
        "domain_new_title": ("New domain", "Новый домен"),
        "domain_new_hint": ("Make a domain: repositories of one subject, shown together", "Создать домен: репозитории одной предметной области, показанные вместе"),
        "fleet_none": ("No fleet", "Без флота"),
        "stopped_unknown": ("stopped sessions are unknown — the job store could not be read", "остановленные сессии неизвестны — каталог заданий не прочитан"),
        "label_save_failed": ("the name was not saved", "имя не сохранено"),
        "incoming_from": ("Incoming from", "Входящее от"),
        "incoming": ("Incoming", "Входящее"),
        "card_no_number_hint": ("this card has no number: it was created without the board's new_card.py script", "у этой карточки нет номера: её завели не через new_card.py"),
        "card_no_number": ("no number", "без номера"),
        "card_number_hint": ("the card's own number — this is the one to say out loud", "номер самой карточки — вслух называют его"),
        // The live terminal (LiveTerminal.swift, after web/js/liveterminal.js).
        "terminal_not_connected": ("the terminal is not connected yet", "терминал ещё не подключён"),
        "terminal_read_only": ("this terminal only shows the session: the control key is unavailable, so typing is off", "этот терминал только показывает сессию: ключа управления нет, поэтому набор выключен"),
        "terminal_not_fitted": ("the terminal could not measure this pane, so it is drawn at its default size — and the session runs at that size too", "терминал не смог измерить панель и нарисован в размере по умолчанию — в этом же размере теперь работает и сессия"),
        "terminal_session_ended": ("the session has ended", "сессия завершилась"),
        "terminal_kicked": ("the session was opened in another window", "сессию открыли в другом окне"),
        "terminal_stream_dropped": ("the daemon closed this terminal's connection, but the session is still running — reopen the session to reconnect", "демон закрыл соединение этого терминала, но сессия продолжает работать — откройте сессию заново, чтобы переподключиться"),
        "terminal_stream_unexplained": ("the terminal stream ended and the daemon could not say whether the session is still running — reopen the session to find out", "поток терминала закончился, и демон не смог сказать, работает ли сессия — откройте сессию заново, чтобы узнать"),
        "terminal_token_refused": ("the panel did not accept this terminal's token — reopen the session to try again", "пульт не принял токен этого терминала — откройте сессию заново, чтобы попробовать ещё раз"),
        "terminal_token_unavailable": ("the terminal could not get its token from the panel", "терминал не смог получить свой токен у пульта"),
        "terminal_no_session": ("there is no such session any more", "такой сессии больше нет"),
        "terminal_key_refused": ("the daemon refused the control key", "демон отверг ключ управления"),
        "terminal_daemon_unavailable": ("the daemon is not running", "демон не запущен"),
        "terminal_connection_lost": ("the terminal connection was lost — reopen the session to reconnect", "связь с терминалом потеряна — откройте сессию заново, чтобы переподключиться"),
        "terminal_reconnecting": ("reconnecting by itself…", "переподключаюсь сам…"),
        "terminal_link_lost": ("the terminal lost its connection", "терминал потерял связь"),
        "terminal_token_stale": ("the panel did not accept this terminal's token", "пульт не принял токен этого терминала"),
        "terminal_font_session": ("session", "сессия"),
        "terminal_font_limit": ("the limit", "предел"),
    ]
}
