# Claude Code и Codex во Fleetdeck. План реализации

> **Execution:** Use $executing-plans task by task. The primary session is the only writer. Permitted native subagents provide read-only exploration and review. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Назначать и менять оркестратора и исполнителя карточки между Claude Code и Codex с согласованной передачей контекста, подключать внешние треды Codex и надёжно вести доску.

**Architecture:** Расширить существующий реестр исполнителей и нативный мастер. Один механизм передачи обслуживает две разные операции записи — закрепление оркестратора во флоте и смену владельца карточки. Обнаружение внешних тредов отделено от права управления.

**Tech Stack:** Go 1.27.4 по `go.mod`, Swift 6.2, AppKit, SwiftTerm, macOS 26+, локальные Unix-сокеты, Codex App Server, Claude daemon, Markdown/YAML, Python 3.

**Spec:** [Назначение, смена и подключение сессий](../specs/2026-12-13-multi-executor-design.md). Исходная версия `v3.0.0`, `cc57097`.

## Общие ограничения

- Два исполнителя. Модель каждого задаётся глобально. Нет селектора модели на карточке или в мастере. Действующие сессии не перенастраивать.
- Старые карточки без `executor` остаются Claude. Старые конфигурации, ключи runtime и история доступны без массовой миграции. Не изменять реальные доски при установке обновления.
- UI — только нативное окно. Ниже `Core` означает `macos/Sources/FleetdeckCore`, `Kit` — `macos/Sources/FleetdeckWindowKit`, `Tests` — `macos/Tests/FleetdeckCoreTests`. Строки интерфейса добавлять в `Core/Strings.swift` на двух языках.
- Передавать зависимости из `cmd/fleetdeck` через `server.Deps` и `server.FleetDeps`, получать флот через `forFleet`. В `internal/state` только данные и логика без ввода-вывода. Все новые маршруты регистрировать в `internal/server/server.go` и проверять в `internal/server/routes_test.go`.
- Работать в отдельной ветке. Для каждой задачи сначала воспроизвести провал указанным тестом, затем повторить его после исправления. Форматировать изменённые Go-файлы через `gofmt`. Перед коммитом выполнить применимые проверки из раздела приёмки. Каждая задача заканчивается отдельным `git commit --signoff` с явным списком файлов.
- Живые проверки проводить на отдельной доске, в одноразовых Git-репозиториях и изолированных профилях. Для Codex использовать защитные маркеры `.fleetdeck-probe`, для Claude — стенд с `-stand-socket` и явным `-stand-claude`. Не направлять пробы в обычную установку. Обращения к модели отделить от тестов без inference.

## Порядок работ

Сначала измерения и общие контракты (1–2). После них исправление доступа к доске (3) и мастер (4–5). Чтение внешних тредов (6) можно делать после 1–2. Право записи во внешний тред (7) зависит от результата отдельной пробы. Передача контекста (8) нужна обеим сменам (9–10). Завершить сквозной проверкой (11) и документацией (12). Блокировка одного способа подключения не должна задерживать остальные сценарии.

### 1. Проверить границы реального API

**Файлы.** Расширить `scripts/codexprobe/control_live_test.go`, `scripts/codexprobe/control_lifecycle_test.go`, `cmd/fleetdeck/runtime_live_test.go`. Добавить `scripts/codexprobe/ownership_live_test.go`. Сверить [App Server](https://learn.chatgpt.com/docs/app-server), справку установленного CLI и `docs/protocol/daemon-control-socket.md`.

- [ ] Зафиксировать версии CLI, сервера и Desktop. В одном CWD открыть два разных треда. Проверить обнаружение с другого клиента по ID, чтение истории без resume, видимость при подключённом TUI, после закрытия, перезапуска и при незавершённом запросе разрешения.
- [ ] Проверить, есть ли способ гарантировать одного писателя. Клиент A держит тред без активного хода, B пытается принять управление, затем A повторно подключается. Критерий успеха — конкурирующий ввод исключён на протяжении владения, включая гонку сразу после проверки. Отдельно воспроизвести потерю соединения владельца и повторную выдачу ожидающего запроса.
- [ ] В двух соседних каталогах `repo` и `board` воспроизвести запись одноразовой карточки из API и терминала при `workspace-write` и `on-request`. Отдельно проверить `read-only`, отказ ОС, отказ Git и запись ответа ревью. Сравнить права при первом запуске и resume. Не выводить текст сессий и секреты.
- [ ] Проверить оба адаптера на ожидание конца хода, прерывание, подтверждение остановки и сохранность незакоммиченных изменений. Зафиксировать, какие операции доказаны для каждой версии. Запускать `go test -count=1 -v ./scripts/codexprobe ./cmd/fleetdeck -run 'Live'` с изолированными параметрами конкретных тестов. `SKIP` оставить отдельным результатом.

**Выход.** Матрица измерений для задач 2, 3, 7 и 8. Без доказательства владения управление внешней сессией остаётся недоступным. Коммит `test(codex): verify thread ownership and board access across clients`.

### 2. Разделить роль сессии, исполнителя и параметры запуска

**Файлы.** `internal/executor/{types,registry,key}.go`, `internal/codex/{adapter,launch}.go`, `internal/codexruntime/{spawn,store,service}.go`, `internal/orchestrator/{claude,launch}.go`, `cmd/fleetdeck/{orchestrator,runtime,settings,collect,codex}.go`, `internal/state/snapshot.go`, `Core/{Settings,Snapshot}.swift`, `Kit/NativeSettings.swift`.

- [ ] В `internal/codexruntime/store_test.go` и `spawn_test.go` воспроизвести отказ `validRecord` для оркестратора без карточки. В `cmd/fleetdeck/orchestrator_test.go` проверить глобальную модель Claude у обеих ролей. В `Tests/SettingsTests.swift` проверить общий выбор без изменения политики разрешений.
- [ ] Добавить `executor.Role` со значениями `worker`, `orchestrator`, `standalone`. Передавать `Role` и `Name` из `StartRequest` через `StartSpec` и `Record`. Пустую роль старой записи с карточкой читать как `worker`. Работнику обязательна карточка внутри доски, оркестратору достаточно доски, подключаемому треду нужны проверенные источник, нативный ID и CWD. Не подставлять фиктивные пути. Имя оркестратора не вычислять из пустого имени карточки.
- [ ] Применить явно сохранённый `workers.model` к новому Claude-оркестратору без наследования рабочего `permission_mode` или отключения sandbox. Codex читает `executors.codex.model`. Проверить одинаковые параметры API и TUI. Вывести в снимке исполнителя, доступные операции, фактическую модель и причину недоступности. Не преобразовывать неопределённое состояние треда в подтверждённую остановку при принятии решений о передаче. Разделить обнаружение CLI и доступность управления.
- [ ] Прогнать `go test -race -count=1 ./internal/executor ./internal/codex ./internal/codexruntime ./internal/orchestrator ./internal/state ./cmd/fleetdeck` и `make test-native`. Проверить старый JSON, несовместимую версию, потерю состояния и запуск без Claude daemon.

**Выход.** Типизированная роль и проверяемые возможности адаптера. Коммит `refactor(executor): support sessions without a worker card`.

### 3. Исправить запись на доску вне рабочего дерева

**Файлы.** `cmd/fleetdeck/{runtime,orchestrator,main,commits}.go`, `internal/codex/{launch,adapter}.go`, `internal/codexruntime/{service,spawn}.go`, `internal/orchestrator/dispatch.go`, `internal/board/{write,committer}.go`. Добавить `internal/codex/access.go` и `access_test.go`. В `Core/Wizard.swift` и `Kit/{Wizard,NativeCardSheet,NativeBoard}.swift` показать фактическую область записи.

- [ ] Воспроизвести выявленный в задаче 1 отказ в `cmd/fleetdeck/runtime_live_test.go`. В `access_test.go` покрыть доску внутри CWD, отдельную доску, симлинк на соседний флот, подмену пути, отказ в доступе и неизменяемый профиль.
- [ ] Реализовать `ResolveAccess(cwd, board, sandbox string) (Access, error)`. Каталог доски получать из настроек выбранного флота. В `Access` хранить проверенные `CWD`, `Board` и `ExtraWriteRoots []string`. Сверить канонические пути и область записи перед запуском. Показывать расширение прав и получать согласие до применения.
- [ ] Применить подтверждённый пробой механизм к созданию треда и `codex resume`. Проверить права для `cards/` и `reviews/<id>/replies.md` после восстановления. Если изменить права уже открытой сессии нельзя, объяснить это до передачи. Не ослаблять действующую политику. Отказ записи, конфликт версии, коммит в очереди и неудачный коммит показать раздельно.
- [ ] В `internal/board/committer_test.go` и `internal/orchestrator/dispatch_codex_test.go` проверить, что успешно записанная карточка при отказе Git даёт ровно одну задачу и повтор коммита не посылает её снова. Запустить `go test -race -count=1 ./internal/board ./internal/codex ./internal/orchestrator ./cmd/fleetdeck` и повторить исходную живую пробу с проверкой соседнего каталога.

**Выход.** Внешняя доска обновляется под рабочей политикой. Проверены реальные байты карточки и запись ревью. Коммит `fix(codex): honor fleet board access across launch and resume`.

### 4. Починить мастер первого назначения

**Файлы.** `internal/orchestrator/{appoint,brief}.go`, `internal/server/{orchestrator,fleetdeps}.go`, `cmd/fleetdeck/{fleets,orchestrator,claudedaemon,main}.go`, `Core/{Wizard,Orchestrator,PanelAPI}.swift`, `Kit/{Wizard,NativeOrchestrator}.swift`.

- [ ] В `internal/orchestrator/appoint_test.go`, `internal/server/orchestrator_test.go` и `Tests/WizardTests.swift` воспроизвести отказ на `codex:<uuid>` и ложное предложение занятой сессии. Проверить старый запрос `{"new":true}`.
- [ ] Расширить `GET /api/orchestrator` и `POST /api/orchestrator` выбором `executor`. Существующую сессию определять через `Registry.ForKey`, новую через `ForID`. Противоречие ключа и выбора отклонять до записи брифа. Сохранить проверку принадлежности флоту, защиту чужого брифа и ожидание готовности Claude. Не назначать уже занятого работника.
- [ ] Передать в `Appointer` реестр вместо прямого вызова Claude. Проверить доступность брифа, создать сессию без задачи, сохранить привязку и отправить инструкцию с идентификатором операции. Проверить отказ закрепления и неоднозначную доставку. Повторный запуск мастера при наличии владельца вести через задачу 9.
- [ ] Для `standalone` сохранять исходную идентичность треда. При назначении проверять полномочия роли по действующему закреплению, без пересоздания runtime. В мастере развести создание и выбор существующей сессии, показывать исполнителя, глобальную модель, причину недоступности, рабочий каталог и предпросмотр брифа. Показывать Codex при недоступном Claude. Проверить первый и дополнительный флоты, переоткрытие, восстановление без повторной инструкции в `cmd/fleetdeck/{fleets,claudedaemon}_test.go` и `Tests/OrchestratorTests.swift`.

**Выход.** `go test -race -count=1 ./internal/orchestrator ./internal/server ./cmd/fleetdeck` и `make test-native` проходят в обеих конфигурациях мастера. Коммит `feat(orchestrator): appoint Claude or Codex from the native wizard`.

### 5. Дать оркестратору рабочие операции и обработку запросов

**Файлы.** `internal/orchestrator/brief.go`, `cmd/fleetdeck/{main,fleets}.go`, `internal/server/{dispatch,requests}.go`, `internal/codexruntime/requests.go`, `Core/SessionSheet.swift`, `Kit/{NativeSessionSheet,NativeOrchestrator}.swift`. Добавить `Kit/SessionRequests.swift` и `cmd/fleetdeck/fleet_command.go` с `fleet_command_test.go`.

- [ ] В `Tests/SessionSheetTests.swift` и `Tests/OrchestratorTests.swift` воспроизвести недоступное подтверждение после закрепления. Проверить запрос с ID 0, вопрос с вариантами, свободный ввод, отмену, устаревший ответ и восстановление связи. В `internal/server/requests_test.go` проверить отправку ответа именно владельцу запроса.
- [ ] Вынести список запросов и действия в общий компонент для колонки и окна сессии. Для свободного ответа использовать существующий `requests/respond`. Неизвестный вид показывать как неподдерживаемый. При смене сессии отменять старые подписки и отбрасывать поздние ответы.
- [ ] Предлагаемый способ обойтись без Claude MCP — узкий локальный интерфейс `fleetdeck fleet status`, `fleetdeck fleet create-card` и `fleetdeck fleet dispatch`. Параметры карточки подавать через stdin. Переиспользовать `FleetDeps.CreateCard` и `StartWork`. Для доступа использовать приватный канал текущего назначения с проверкой владельца, флота и версии закрепления. Не передавать секреты в аргументах, брифе или логах. Проверить доступность канала из sandbox до обещания операций в брифе.
- [ ] Проверить создание и запуск по одной карточке каждого исполнителя из Codex без Claude-плагина. Чужой флот и отозванное назначение должны получать отказ до запуска. Прогнать `go test -race -count=1 ./cmd/fleetdeck ./internal/orchestrator ./internal/server ./internal/codexruntime` и `make test-native`.

**Выход.** Закреплённый Codex может управлять задачами через Fleetdeck и принимать ответы оператора. Коммит `feat(orchestrator): expose fleet actions and pending requests to the active lead`.

### 6. Показать внешние сессии Codex в режиме чтения

**Файлы.** Добавить `internal/codexruntime/discovery.go`, `internal/server/external.go` и их `_test.go`. Изменить `internal/codexruntime/{native,history}.go`, `cmd/fleetdeck/{codex,main}.go`, `Core/{PanelAPI,SessionList,SessionSheet}.swift`, `Kit/{NativeSessions,SessionsView,NativeSessionSheet}.swift`.

- [ ] В `discovery_test.go` записать все обращения к подставному серверу. Проверить две сессии в одном каталоге, разные каталоги, загруженный тред вне первой страницы, дубли, подагента, остановленный runtime, исчезнувший тред и повторяющийся курсор. Любой RPC с побочным эффектом при просмотре проваливает тест.
- [ ] Через `GET /api/codex/external` объединить страницы `thread/list` и `thread/loaded/list`. Уточнять метаданные через `thread/read`. Сопоставлять по источнику и ID, скрывать дубли собственных runtime. Вернуть `ref`, название, каталог, состояние, время и доступность подключения. `ref` — локальная ссылка на результат обнаружения, не ключ управляемой сессии.
- [ ] В `GET /api/codex/external/{ref}/history` выдавать страницы `thread/turns/list` по запросу. Не включать содержимое в общий snapshot. Не создавать процесс для просмотра. При недоступном источнике показывать ошибку и повтор чтения, не пустой успешный результат.
- [ ] Проверить список, поиск, чтение истории и отсутствие ввода, resize, stop и отправки в `Tests/{SessionList,SessionSheet,PanelAPI}Tests.swift`. Выполнить `go test -race -count=1 ./internal/codexruntime ./internal/server ./cmd/fleetdeck` и `make test-native`.

**Выход.** Внешний тред можно найти и прочитать без изменения его состояния. Коммит `feat(codex): browse external threads without resuming them`.

### 7. Подключить исходный тред по явному действию

**Файлы.** `internal/codexruntime/{store,spawn,service,observe}.go`, `internal/codex/adapter.go`, `internal/server/external.go`, `cmd/fleetdeck/codex.go`, `Kit/NativeSessionSheet.swift`. Добавить `internal/codexruntime/adopt.go` и `adopt_test.go`.

- [ ] Проверить результат пробы 1. Если сервер не способен исключить конкурирующую запись, проверить отказ `ownership_unverified` в UI и API, оставить доступным чтение. Отметить этап подключения незавершённым и задокументировать требование к протоколу. Не выдавать локальный lock за гарантию против Desktop.
- [ ] Для подтверждённого режима в `POST /api/codex/external/{ref}/connect` повторно проверить источник, права, CWD, состояние, ожидающие ответы и владельца. Сериализовать подключение по паре источник и thread ID между процессами Fleetdeck. Повторный запрос возвращает один и тот же ключ.
- [ ] Создать запись `standalone` с исходным `ThreadID` и новым ключом Fleetdeck либо найти сохранённую. Использовать ветку `thread/resume` в `registerThread`. Запретить `thread/start`, переименование, fork, перенос настроек и отправку задачи при подключении. Проверять владение после восстановления. При утрате отключить ввод, не останавливая чужую работу.
- [ ] В `adopt_test.go` и `cmd/fleetdeck/runtime_live_test.go` проверить две панели, параллельный ввод из CLI или Desktop, повторное открытие, совпадение ID, доступность старого ответа, отсутствие нового хода и повторного runtime. Выполнить `go test -race -count=1 ./internal/codexruntime ./internal/codex ./internal/server ./cmd/fleetdeck`, `make test-native` и двухклиентную пробу.

**Выход.** Критерий полного подключения — тот же тред с историей и подтверждённым единственным писателем. Коммит положительного сценария `feat(codex): adopt an external thread under verified ownership`.

### 8. Реализовать общую передачу контекста и восстановление

**Файлы.** Добавить `internal/orchestrator/{transfer,summary,transfer_store}.go`, `internal/server/transfer.go` и соответствующие `_test.go`, `Core/Transfer.swift`, `Kit/TransferSheet.swift`, `Tests/TransferTests.swift`. Изменить `internal/executor/{types,registry}.go`, `internal/orchestrator/claude.go`, `internal/transcript/{locate,lastwords}.go`, `internal/codexruntime/{history,deliver,stop}.go`, `cmd/fleetdeck/{fleets,main}.go`.

- [ ] В `summary_test.go` собрать карточку с незавершённым ревью и флот с двумя разными проектами. Проверить обязательные разделы из дизайна, полноту ссылок, отсутствие другой доски, секретов, рассуждений, черновиков ревью и сырых выводов инструментов. Для недоступной истории показать пробел и разрешить ручное дополнение. Чтение сводки не должно возобновлять остановленные сессии.
- [ ] Ввести `POST /api/transfers/preview` с `kind` (`orchestrator` или `card`), `card` для карточки, `expectedSession`, целевым `executor` и при выборе существующей сессии `targetSession`. Вернуть `operationId`, `revision`, `state`, `summary`, `warnings` и разрешённые действия. Вынести просмотр и редактирование в общий экран. Показать точный итоговый текст до передачи, в том числе инструкцию и ссылки.
- [ ] Реализовать `GET /api/transfers/{id}` и `POST /api/transfers/{id}/actions` с `action`, `revision` и одобренной `summary` при `confirm`. Действия `wait`, `interrupt`, `cancel`, `confirm`, `reconcile` должны переживать закрытие окна. По умолчанию ждать. После `interrupt` подтвердить конец хода и перечитать результаты. Если безопасное прерывание недоступно, объяснить причину. Изменившаяся версия даёт HTTP 409 и обновлённый предпросмотр.
- [ ] Реализовать состояния `waiting → preview → prepared → source_stopped → bound → sent` и отдельные `cancelled`, `rejected`, `unknown`. В `transfer_store.go` сохранять этапы и идентификаторы до внешних эффектов в приватном каталоге с атомарной заменой файла. Защитить старую и новую сессии, флот или карточку и рабочее дерево от конфликтующих операций. Между ожиданием и подтверждением повторно сверить владельца, актуальность сводки и полномочия.
- [ ] Добавить восстановление по журналу, реальному закреплению или карточке, статусу сессий и квитанции. При потере ответа Claude не считать произвольную ошибку гарантией недоставки. Сомнительную отправку не повторять. Возврат после подтверждённой остановки получателя оформлять как отдельную смену с актуальными данными.
- [ ] В `transfer_test.go` и `transfer_store_test.go` остановить процесс после каждого перехода, включая промежуток между отправкой и сохранением ответа. Проверить повторное подтверждение из двух окон, отмену, зависший ход, запрос разрешения, недоступного получателя и потерю ответа. Ожидать максимум одну доставку. Запустить `go test -race -count=1 ./internal/orchestrator ./internal/server ./internal/codexruntime ./internal/transcript` и `make test-native`.

**Выход.** Одна проверяемая процедура с разными способами сохранения владельца. Коммит `feat(orchestrator): coordinate reviewed context transfers and recovery`.

### 9. Сменить действующего оркестратора в панели

**Файлы.** `Kit/{NativeOrchestrator,Wizard}.swift`, `Core/{Orchestrator,Wizard}.swift`, `cmd/fleetdeck/{fleets,main,claudedaemon}.go`, `internal/config/{write,fleets_write}.go`, `internal/server/{api,orchestrator}.go`, `internal/fleet/fleet.go`, `internal/orchestrator/appoint.go`.

- [ ] В `Tests/{Orchestrator,Wizard}Tests.swift` проверить доступность действия смены при открытом терминале, остановленном оркестраторе и недоступном источнике. Действующий владелец, работник карточки и сессия другого флота не должны предлагаться как свободные кандидаты.
- [ ] Открывать мастер прямо из колонки, не закрывая старый терминал при просмотре. Подставить текущий флот и ключ. Разрешить нового и свободного подключённого получателя. В сводке сохранить задачи и ответственных. При подтверждении применить протокол 8.
- [ ] В проверке закрепления сравнить ожидаемый и реальный ключ под блокировкой записи конфигурации. Сохранить комментарии и другие флоты. Защитить прежние маршруты назначения и `PATCH /api/config` от обхода смены. Переключить уведомления, доступ к операциям флота, запросы и терминал. В `orchestratorWaker` учитывать актуальный ключ и этап смены.
- [ ] В `cmd/fleetdeck/{fleets,claudedaemon,orchestrator}_test.go` и `internal/config/fleets_write_test.go` проверить A→B и B→A, попытку двойного назначения, сбой сохранения, перезапуск, повторное открытие и неизменность всех worker ID. Запустить `go test -race -count=1 ./internal/config ./internal/fleet ./internal/orchestrator ./internal/server ./cmd/fleetdeck` и `make test-native`.

**Выход.** В каждом флоте только один действующий оркестратор. Коммит `feat(orchestrator): switch the active lead from the fleet panel`.

### 10. Передать карточку с рабочим деревом и ревью

**Файлы.** `internal/board/{card,write,history,committer}.go`, `internal/orchestrator/{dispatch,cleanup}.go`, `internal/server/{api,stagebyhand,review,session_cards}.go`, `cmd/fleetdeck/{main,review,cleanup}.go`, `Core/{CardSheet,BoardMove}.swift`, `Kit/NativeCardSheet.swift`, `plugin/templates/board/scripts/validate_cards.py`. Добавить `internal/board/transfer.go` и `transfer_test.go`.

- [ ] В `internal/board/transfer_test.go` воспроизвести запрет смены пары существующим `SetFields`. Добавить отдельную операцию `TransferOwner(path string, expected OwnerRevision, next Owner) error`. `Owner` содержит `Executor` и `Session`. `OwnerRevision` фиксирует старую пару, ID, хеш файла, стадию, repo и worktree. Сравнить значения после повторного чтения. Валидировать новую пару целиком, делать одну атомарную запись и одну постановку в очередь коммитов. Общий PATCH не расширять для произвольной перезаписи владельца.
- [ ] На `new` без сессии менять только `executor` без запуска. Для назначенной карточки разрешить передачу на `active`, `review`, `blocked`. Для `done` оставить историю. Сохранить стадию, прогресс, лог, остальные поля, форматирование, вложения и номер. Обработать отсутствие `executor` в старом файле.
- [ ] В `cmd/fleetdeck/review.go` устранить зависимость от Claude job store при поиске каталога Codex. Проверить рабочее дерево по абсолютному `worktree` либо подтверждённому каталогу сессии. Сверить репозиторий, ветку, HEAD и изменённые файлы. При неоднозначности не подменять checkout значением `repo`. Не делать stash, reset, checkout, commit или очистку рабочей копии. Запустить нового исполнителя в том же дереве без начального промпта. Если worktree или последняя запись в логе изменились при остановке, обновить предпросмотр. Согласованный текст дать только после привязки. Заменить начальный `CodexTask` для передачи отдельной инструкцией продолжения без `active/10`.
- [ ] В `reviews/<cardID>` сохранить `comments.json`, `rev`, раунды и `replies.md`. Историю бывших владельцев извлекать из завершённых локальных записей передачи, дополнять `SessionCards` без влияния на `fleet.Claims`. При смене адресата отменять устаревшие сообщения и закрытие. Не перенаправлять старые команды новому агенту. При `done` архивировать результат последнего исполнителя ровно один раз.
- [ ] Проверить обе стороны передачи с незакоммиченным файлом, отличающимся worktree, открытым ревью, отказом записи и Git, внешней правкой и двумя окнами. В `internal/board/{executor,history,write}_test.go`, `internal/review/{review,store,replies}_test.go`, `Tests/CardSheetTests.swift` и `plugin/templates/board/scripts/test_validate_cards.py` сравнить состояние до и после. Прогнать `go test -race -count=1 ./internal/board ./internal/review ./internal/orchestrator ./internal/server ./cmd/fleetdeck`, `make test` и `make test-native`.

**Выход.** Сохранённые файлы, контекст, ревью и история остаются доступны. Коммит `feat(board): transfer a card without resetting its work or review`.

### 11. Сквозная приёмка и проверки проекта

**Файлы.** `scripts/ci-window-stand.sh`, `macos/Sources/FleetdeckWindowKit/StandProbe.swift`, `cmd/fleetdeck/runtime_live_test.go`, `scripts/codexprobe/ownership_live_test.go`. Стенд готовить по `docs/engineering/{dev-app,window-and-panel,local-review}.md`.

- [ ] Сначала воспроизвести на базовой версии отказ назначения Codex и отсутствие смены в колонке. На новой сборке проверить те же действия в настоящем окне на изолированном стенде. Сохранить обезличенные снимки интерфейса и счётчики операций тестового сервера. Не использовать установленную копию как стенд.
- [ ] Выполнить матрицу ниже. Для каждого случая различать результат автоматического теста, живого прогона и непроверенное поведение. Проверять продолжение по заранее известному решению и следующему шагу в тестовой задаче.
- [ ] Прогнать `go mod verify`, `make lint`, `make test`, `make test-native`, `make build` и `make verify-ldflags`. Проверить релевантные задания `.github/workflows/ci.yaml`. Не считать пропущенные живые проверки успешными.

| Сценарий | Проверяемый результат |
| --- | --- |
| Создать Claude и Codex по очереди в каждом из двух флотов | Бриф и глобальная модель правильные, запросы видны в колонке, другой флот неизменён |
| Сменить оркестратора Claude → Codex → Claude | Переданы решения и ожидаемые действия, текущие работники и их треды сохранены, старый оркестратор не пробуждается |
| Передать карточку в обе стороны на трёх стадиях | Сохранены точные байты незакоммиченных изменений, работа и ревью продолжаются с прежнего шага |
| Дождаться, прервать, отменить, потерять соединение | Нет второго задания, у оператора виден текущий владелец и безопасное следующее действие |
| Просмотреть и подключить внешние CLI и Desktop | Просмотр без мутаций, подключение того же ID только при исключении второго писателя. Недоказанное владение помечено ограничением |
| Доска за пределами репозитория | Запись карточки и ответа ревью проходит с разрешённым доступом. Соседний флот недоступен. Отказ Git не повторяет запуск |
| Перезапуск во время передачи и закрытие карточки | Доставка не дублируется, архив содержит один финальный ответ, можно посмотреть историю прежнего исполнителя |

**Выход.** Отчёт по матрице, версиям клиентов и ограничениям. Коммит `test(fleet): exercise cross-executor workflows in the native window`.

### 12. Обновить документацию после проверки поведения

**Файлы.** `README.md` и `README.ru.md`, парные `docs/{en,ru}/{getting-started,configuration,board-convention,orchestrator,limitations}.md`, `docs/engineering/{codex-integration,orchestrator-wizard,packages,local-review}.md`, `plugin/templates/board/README.md`, `plugin/skills/{fleet-orchestrator,card-keeping}/SKILL.md`.

- [ ] Сверить тексты с матрицей. Описать глобальные модели, создание и замену оркестратора, подключение внешних сессий, предпросмотр передаваемых данных, ожидание и прерывание, восстановление и смену исполнителя на ревью. Отдельно указать границы доступа к доске, совместимость старых карточек и различие между записью и коммитом.
- [ ] В инженерной заметке отделить исторические измерения от проверенного состояния. Убрать устаревшее утверждение об отключённой интеграции. Записать, какие версии подтверждают исключительное владение, и дать воспроизводимую проверку. Не обещать режимы, которые прошли только на заглушке.
- [ ] Проверить встроенный бриф обоих языков. Описание `orchestrator.md` влияет на реальные сессии. В шаблоне и навыках сохранить границы записи и совместимость Claude. Если шаблон менялся, проверить `plugin/scripts/upgrade-board.sh` на копии без изменения рабочих досок.
- [ ] Выполнить блок `docs-parity` из `.github/workflows/ci.yaml`, сверить ссылки и запустить `go test -count=1 ./internal/orchestrator ./internal/config ./plugin/...`. После изменения встроенных текстов повторить проверки из задачи 11.

**Выход.** Английская и русская документация описывают одинаковые проверенные сценарии. Коммит `docs(fleet): explain executor selection, session transfers and access limits`.
