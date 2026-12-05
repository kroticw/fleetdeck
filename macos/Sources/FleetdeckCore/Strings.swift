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
    ]
}
