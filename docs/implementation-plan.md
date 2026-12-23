# TaskCheck v3.0 · журнал поставки

M0 и M1 проверены офлайн. Для M2.1–M2.4 проверен путь от утверждённого реестра через CLI до вердикта на двойниках. Живые проверки вынесены в отдельные цели. Статус `blocked` означает, что для завершения этапа нужна дополнительная работа или внешняя среда. Имена будущих тестов плановые.

| Этап | Статус | Критерии | Команды проверки | Фактический результат | Следующий шаг |
|---|---|---|---|---|---|
| M0 | verified_offline | Строгий YAML, доверие, CLI, снимок Git, индекс манифестов, doctor, локальный план | `make build check race` | Сборка, формат, vet, тесты и race прошли. T01–T03 зелёные | Проверить совместимость со сквозным прототипом M1 |
| M1 | verified_offline | От тикета до кодов §12 на двойнике, слепая сверка, обязательства, Auto, редакции, очередь, SQLite и отчёты | `make build check race test-contracts test-e2e demo` | Проверены 15 T-ID, таблица решений и служебные коды. В статической симуляции APP-312 получен код 20 | M2.1 по отдельному заданию |
| M2 | blocked | MVP на пяти проектах, семь ролей, два CLI и оба хоста, лимиты, оспаривание, полный повтор | `make check race test-sandbox test-live test-eval` | Интеграция review и recheck проверена офлайн | Проверить стенд OCI, браузер и живые интеграции |
| M2.1 | verified_offline | Go, HTML, JSON, CSV, регрессия по политике, приоритет нарушения и полный повтор | `make test-e2e demo test-backend` | На двойнике contacts и members дали 10, 0 и 20. Контроль T49 проверен. Docker вернул SKIP | Повторить test-backend на Docker |
| M2.1 · ядро | verified_offline | Адаптеры, Auto, приватность, спор, доставка, отмена и сводка | `go vet ./...`, `go test ./...`, `go test -race ./...` | Офлайн-проверки прошли, включая два формата CLI и конкурентную доставку | Проверить допущенные версии в синтетическом проекте |
| M2.1 · Live | blocked | Штатный вход, транспорт, модель и изоляция | `TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live` | Реальные обращения запрещены для этой задачи | После разрешения повторить для каждого допущенного профиля |
| M2.2 | verified_offline | Заморозка реестра до тикета, четыре проекции orders, запрет поздней операции | `make test-e2e test-backend` | Проверены оба формата, отсутствие параметра, состав по ID и пробелы при неполном реестре | Повторить test-backend в OCI |
| M2.3 | blocked | Геометрия, действие и PNG независимо на двух экранах | `make test-e2e test-web` | Web на двойнике дал 10, 0 и 20. Docker вернул SKIP. Нет OCI-браузера и образа Node | Проверить диагностику хоста и рабочее исполнение после подключения OCI-браузера |
| M2.4 | blocked | Learning на общем снимке, повторный вход, изоляция учеников и независимый API | `make test-e2e test-fullstack` | На двойнике API проверены коды 10, 0 и 20. При обязательном UI остался пробел. Docker вернул SKIP | Проверить контейнер и взаимодействие клиента с API через браузер |
| M2.4 · Auto | verified_offline | Семь ролей, состав по фактам, обязательные вопросы, воспроизводимость и объяснение | `make test-routing` | T76, T77 и T84 прошли, включая CLI, исправление неполного плана и код 20 | Сопоставить решения с наблюдениями при сквозной проверке |
| M2.5 | blocked | Второй CLI, обёртки, изоляция контекста, повтор доставки, один профиль и смена оркестратора | `make test-plugins test-host-contracts test-live` | Оба протокола проверены на записях. Хосты и подписки не запускались | Проверить обёртки, записать версии и матрицу совместимости |
| M2.6 | blocked | 20 пар, 40 контрольных и 160 оценок A–D, разбор качества планов, ручных правок и цен | `make test-eval test-sandbox test-live` | Не запускался | Выпустить docs/evaluation.md и отдельный итог MVP |
| M3 | blocked | 16 ролей, специализации, Matrix, Manual, Hybrid, Budget, квоты, resume и external-json-v1 | `make check race test-routing test-contracts` | Не запускался | Проверить расширения и конкурентные резервы |
| M4 | blocked | Jira, PR, bundle, контракты, Figma, БД, события, нагрузка, CI, мутации, check-runner-v1 | `make check race test-contracts test-e2e test-sandbox` | Не запускался | Выполнить группы §17 и матрицу ниже |
| M5 | blocked | Выборочный повтор против полного, память, статистика, HTML и отзывы по условиям | `make check race test-e2e` | Не запускался | Сверить инвалидацию и приватность |
| M6 | blocked | Чистая установка, миграция, обновление и удаление на macOS arm64 и Linux amd64/arm64, CI, README, инструкции и суммы | Все команды §18.2 и `make test-live` | Не запускался | Повторить T01–T88 и сверить комплект §18.1 без публикации |

## Проверка M0 · 23 декабря 2026

Go 1.27.5, macOS arm64, Apple Git 2.54.0. В PATH выбран установленный Go 1.27.5. Окружение для повтора — `export GOFLAGS=-mod=readonly GOPROXY=off GOTOOLCHAIN=local GOCACHE="$PWD/tmp/gocache"`.

| Команда | Результат |
|---|---|
| `make build` | Код 0, бинарник `tmp/taskcheck`. Sandbox запретил Go создание каталога stat-кэша в кэше модулей (operation not permitted). Сборка завершилась без этой записи, права не менялись |
| `make fmt-check` и `go vet ./...` | Код 0, замечаний нет |
| `go test ./...` и `go test -race ./...` | Код 0 в обоих прогонах. T01–T03, конфликты CLI, коды 2/3/4/130, политика, ввод, discovery и doctor на двойниках |
| `tmp/taskcheck config validate --config testdata/config/solo.yaml --show-effective` | Код 0, показаны эффективные настройки |
| `tmp/taskcheck plan --jira X --pr 33 --format json` | Код 0, один документ с пробелами обоих источников и нулём вызовов |
| `make <цель>` для всех 13 заглушек §18.2 | Проверен только отказ с unsupported и ненулевым кодом, включая test-live и demo |

Локальный первый запуск после сборки — `tmp/taskcheck plan --task ./task.md --scope worktree --dry-run` из корня Git с существующим файлом задачи. Без `--include-untracked` неотслеживаемые файлы не входят в снимок. Поля, границы чтения и ограничения переименований описаны в [решениях](decisions.md).

Проверки Git проводились во временных репозиториях. Фактические модели, внешние источники, стенд OCI, хосты и Linux не проверялись. Они вне M0. Диагностика CLI проверена с подменёнными версиями и справкой. Для Live после реализации и разрешения — `make test-live`, для OCI — `make test-sandbox`, для целевых платформ — повтор §18.2 на каждой архитектуре.

## Проверка M1 · 23 декабря 2026

Go 1.27.5, macOS arm64. Использовано то же офлайн-окружение, что в M0. Конфигурация разработчика, подписки и сеть не требуются. Все Git-фикстуры и базы тестов создаются во временных каталогах.

| Команда | Результат |
|---|---|
| `make build` | Код 0, локальный бинарник `tmp/taskcheck`. Sandbox отклонил запись stat-кэша Go в каталог модулей с `operation not permitted`. Сборка закончилась без записи |
| `make fmt-check`, `go vet ./...` | Код 0, замечаний нет |
| `go test ./...`, `go test -race ./...` | Код 0, включая M0, новые T-ID и дополнительные проверки ниже |
| `make test-contracts` | Код 0. Схемы, контроль ссылок, изоляция, план, вердикт, очередь, повтор и лимит вызовов |
| `make test-e2e` | Код 0. Проверены команды CLI на временных Git-репозиториях, повторная выдача, правки, полномочия и актуальность |
| `make demo` | Код цели 0. Внутренний результат `inconclusive`, код 20. Два критерия `not_verified`, 2/2 ревью завершены, 3 вызова на план и 2 на ревью, исполнений рецептов 0 |

Первый запуск — `make demo`. Тикет, три слоя исходников, политика, настройки, правка и записи ответов находятся в [testdata/acceptance/contacts](../testdata/acceptance/contacts/). Демо создаёт базу, кандидата и исправленную версию в отдельном каталоге, проверяет первого кандидата и печатает Markdown. Временное состояние теста удаляется при завершении.

Для отдельной симуляции на синтетическом репозитории передать `--demo FILE` с записями для выбранного тикета и конфигурацию Auto. Пример формы команды — `tmp/taskcheck plan --explain --repo REPO --base BASE --head HEAD --task TASK --demo ANSWERS --config CONFIG`. При использовании политики поместить её доверенную копию в каталог политик по D-003. Утверждение текста в терминале — `tmp/taskcheck requirements approve --repo REPO --task TASK`. Дальше доступны `plan --revise PLAN_ID --patch FILE`, `review --plan PLAN_ID`, `status --request-id KEY` и `report RUN_ID --format md|json|host-summary`. Для поиска по ключу передать `--request-id KEY` при старте. Отчёты сохраняются в `$XDG_STATE_HOME/taskcheck/runs/RUN_ID/report.{json,md}`, по умолчанию под `~/.local/state`. Контракты и ограничения описаны в D-005–D-007.

Дополнительные проверки §17

- `TestContractDecisionTable`, `TestContractStatusesAndLabels`, `TestContractCI` — коды 0/10/20/21, приоритет нарушения, отсутствие данных, актуальность, разные статусы, метки в JSON и первой строке Markdown, запрет приёмки симуляции и чужого снимка.
- `TestCLIConflicts`, `TestServiceCodes`, `TestContractStoredFailures`, `TestContractActiveReplay` — коды 2/3/4/130 и 22, статус и повторная отмена.
- `TestContractQueue`, `TestContractQueueCancellation`, `TestContractReservations` — зависимости, лимиты, таймаут, отмена, транзакции двух соединений, события UTC и права на БД.
- `TestContractRecordedResponses`, `TestContractReviewReferences` — форматы записей, дубли ключей, неизвестные поля, посторонние ссылки и вымышленные доказательства.

Граница M1 — локальный текст, один репозиторий, статическая симуляция. Содержимое CSV, поведение API, реальная изоляция CLI и OCI не проверялись. Для M2 предусмотрены `make test-sandbox` и отдельно разрешённый `make test-live`. Ручной диалог утверждения в TTY не проходился. В тестах запись владельца внесена через интерфейс хранилища. Проверка доверенных версий не переносит базу утверждений между машинами. Рабочие адаптеры, переносимые наборы `--criteria`, восстановление после аварии и последующие этапы остаются за границей этой поставки.

## Проверка ядра M2.1 · 23 декабря 2026

Go 1.27.5, macOS arm64. Применены офлайн-переменные M0. Версии модулей и кэш зависимостей не менялись. Решения и условия допуска описаны в [D-008–D-010](decisions.md#d-008--допуск-cli-и-формат-ответов).

| Команда | Результат |
|---|---|
| `make fmt-check`, `gofmt -l testdata/providers/*.go`, `go vet ./...` | Код 0, замечаний нет |
| `go test ./...`, `go test -race ./...` | Код 0 в обоих прогонах. Синтетические записи, временные каталоги и SQLite, подмена процессов, отдельная собранная CLI-заглушка |
| `env -u TASKCHECK_LIVE make test-live` | Ожидаемый отказ, напечатано `skipped`, код 2. CLI провайдера не запускался |

В T12 и T13 использованы [безопасные записи](../testdata/providers/) и подменяемый исполнитель. Положительный путь `doctor --live` проверен только на нём. T14 проверяет опровержение с выданной строкой, отказ при чужой ссылке и предел в два служебных вызова. В T30 проверены пакеты, вывод, приватная БД и файлы отчёта. В T44 проверены оба потока хоста и отзыв разрешения.

В T63 на подменённом процессе первая доставка остановлена внутри планирования, её вывод отброшен. Статус вернул ID, повтор дал 22, после завершения расход не изменился. Положительный исход подан на границе хранилища отдельно от статического разбора. При движении HEAD и неизвестной актуальности получен код 20 с `original_exit=0`. Отдельно проверены stdin, старт плана, новый ключ, полный повтор и двойная отмена. T64 проверяет общую проекцию обоих хостов и запрет приёмки в CI.

Офлайн-часть T15 проверяет `TASKCHECK_CHILD`. Для T43 и T65 собран локальный бинарник. Метка stdin обнаружена во всех вариантах, метки глобальных инструкций и соседней сессии видны в положительном контроле и отсутствуют в чистом. Проверены постороннее изображение, коннектор и незаявленный инструмент. Канал наблюдения локальный, без открытия сетевого порта.

**Live остаётся blocked.** Реальные версии, авторизация и состав исходящих запросов не проверены. После отдельного разрешения и проверки транспорта по §10.3 на синтетических данных повторить `TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live`, заменяя `solo` на ID каждого допущенного профиля. Цель запускает синтетическую диагностику одного профиля. Для T15 дополнительно нужны запуски одного бинарника из терминала и обоих хостов по §10.5. Для T43 нужен контроль фактического контекста установленного Codex по §19. Обёртки и интеграция со стендом в объём ядра не входят.

## Проверка маршрутизации M2.4 · 23 декабря 2026

Go 1.27.5, macOS arm64, офлайн-окружение M0. Для проектов orders, web и learning тесты читают первый публичный тикет проекта из `testdata/projects/suite.yaml` и индексируют дерево `base` через discovery. Маршрутизатор получает текст, снимок, карту, критерии и применимую политику. Смена задачи на том же дереве меняет состав специалистов. Выбор и ограничения описаны в [D-011](decisions.md#d-011--выбор-специалистов-и-границы-m2).

| Команда | Результат |
|---|---|
| `make test-routing` | Код 0. T07, T76, T77, T84 и правки плана. Для orders нет клиентских и визуальных назначений, для web проверены клиент и визуальное соответствие, для learning добавлены API, сохранение состояния и контроль доступа |
| `go test -count=3 ./internal/routing` | Код 0. Три повтора, перемешанные предложения, устранение дублей, резерв обязательной роли, независимая сессия, приоритеты и шесть причин отклонения |
| `gofmt -l cmd/taskcheck internal/app internal/domain internal/routing internal/planner prompts roles`, `go vet ./...` | Пустой вывод, замечаний нет |
| `go test ./...`, `go test -race ./...` | Код 0 в обоих прогонах, гонок не обнаружено |

В T77 на границу вердикта переданы одинаковые тестовые наблюдения по всем обязательствам. При наличии эксперта код 0, при исключении обязательной роли код 20. Отдельно проверены повторный пропуск назначения планировщиком, ограниченный бюджет и отказ в передаче исходников всем профилям ревью. Доказательства, полученные от реального исполнителя, в этом потоке не собирались. Вне объёма остались `make test-fullstack` и `TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live`. Для них нужны подготовленный стенд и отдельное разрешение на живые вызовы.

## Проверка исполнения в review и recheck · 23 декабря 2026

В `cmd/taskcheck` проверен разбор аргументов и диспетчер CLI. В тесте используются приватные настройки и SQLite, имитация чтения Git-объектов, экспорт снимка в отдельный каталог и тестовый адаптер моделей. Патчи демо применяются к временным копиям через `patch`. Рабочее дерево намеренно пустое. Реестры находятся в [testdata/registries](../testdata/registries/), их контрольные суммы записаны в `SHA256SUMS`. Утверждённые версии хранятся отдельно от кандидата. Учёт самостоятельного переноса требует дополнительного прогона с настоящей моделью.

| Команда | Результат |
|---|---|
| `make fmt-check`, `go vet ./...`, `go vet -tags sandbox ./...`, `go vet -tags 'sandbox browser' ./...` | Код 0 |
| `go test ./...` и `go test -race ./...` с фильтром ниже | Код 0 в обоих прогонах, гонок не обнаружено |
| `make test-e2e GOFLAGS='-mod=readonly -skip=^TestE2E_'` | Код 0. Все новые офлайн-пути через CLI, включая разные порядки T37, повторное чтение T42, T49 и смену реестра T78 |
| `make demo` с зависимостью `make examples` | Код 0. [Примеры JSON и Markdown](../examples/reports/) содержат `simulation=true`, `evaluation=false`, `execution=replay`. Утечка даёт 10, полный повтор после исправления даёт 0 с `fixed`, отсутствие строки даёт 20 |
| `make test-sandbox` | Код 2. Все шесть тестов сообщили SKIP. Песочница запретила подключение к сокету Docker при `GET /version` с `connect: operation not permitted`. Контейнеры и Chrome не запускались. `ALLOW_SKIP=1` допускает пропуск, сохраняя ошибку при падении теста |

Из-за запрета Git-записи пропущены прежние тесты, которые создают репозитории и коммиты во временных каталогах. Для воспроизведения использован Go 1.27.5 с `GOPROXY=off`, `GOTOOLCHAIN=local`, `GOCACHE=$PWD/tmp/gocache` и следующим фильтром.

```sh
export GOFLAGS='-mod=readonly -skip=^(TestE2E_.*|TestT02_.*|TestLocalDiscovery|TestT03_GitScopes|TestT03_SourceChanged|TestT78_SeparateHistories|TestT36_T41_TestChanges|TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts|TestT45_Members|TestT57_T69_Orders|TestT70_T71_T72_WebAssets|TestT73_T74_T75_Learning|TestT76_ExplainRouting|TestT77_NoPermittedReviewer)$'
```

Для проверки стенда вернуть `GOFLAGS=-mod=readonly`. Цель `make test-backend` запускает `TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`, `TestT45_SandboxBackendMembers`, `TestT57_T69_T78_SandboxBackendOrders` и `TestT49_SandboxBackendRecheck`. Для этих тестов и `TestT73_T74_T75_SandboxFullstackLearning` из `make test-fullstack` обязательны `simulation=true` и фактическое исполнение в OCI. Проверяется один ELF сервера со встроенным клиентом. Код 0 для learning относится к API. Отдельная проверка с обязательным UI требует 20 при отсутствии браузерного доказательства. Ввод через форму и перезагрузка страницы в OCI остаются заблокированы.

`make test-web` запускает `TestT70_T71_T72_SandboxWeb`. Без OCI-браузера рабочий результат остаётся 20. Диагностика `TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web` требует Docker и локальный Chrome. Измерения хоста помечаются `isolation_degraded`. Офлайн используются синтетические кадры и заранее подготовленный эталон. Несовместимый или отсутствующий эталон оставляет визуальный пробел при отдельных результатах действия и геометрии.

В матрице `verified_offline` относится к указанным тестам. Для T73–T75 это независимые наблюдения API, для T78 — контроль каталога и изоляции, для T83 — компонентные проверки и запрет зачёта UI по API. Готовность живой интеграции не заявляется.

## Матрица §17

| ID | Этап | Тест | Статус |
|---|---|---|---|
| T01 | M0 | `TestT01_StrictYAML` | verified_offline |
| T02 | M0 | `TestT02_DryRunIsLocal`, `TestT02_LocalFileAndEmptyChanges`, `TestT02_ExportDoesNotModifyCheckout` | verified_offline |
| T03 | M0 | `TestT03_GitScopes`, `TestT03_SourceChanged` | verified_offline |
| T04 | M1 | `TestT04_BlindPacket` | verified_offline |
| T05 | M1 | `TestE2E_T05_OutsideDiff` | verified_offline |
| T06 | M3 | `TestT06_MatrixIsolation` | blocked |
| T07 | M1 | `TestT07_AutoProfile` | verified_offline |
| T08 | M1 | `TestE2E_T08_MissingRequirements`, `TestT08_AmbiguousRequirement` | verified_offline |
| T09 | M1 | `TestT09_FindingIdentity` | verified_offline |
| T10 | M1 | `TestT10_PartialBlocker` | verified_offline |
| T11 | M1 | `TestE2E_T11_StableReport` | verified_offline |
| T12 | M2 | `TestT12_CLIResults` | verified_offline |
| T13 | M2 | `TestT13_BillingIsolation`, `TestT13_ProfileAdmission` | verified_offline |
| T14 | M2 | `TestT14_Adjudication` | verified_offline |
| T15 | M2 Live | `TestT15_RecursiveLaunch` (verified_offline), запуск из двух хостов (Live) | blocked |
| T16 | M3 | `TestT16_ProfileModes` | blocked |
| T17 | M3 | `TestT17_CostReservation` | blocked |
| T18 | M3 | `TestT18_ResumeBudget` | blocked |
| T19 | M3 | `TestT19_RoleInheritance` | blocked |
| T20 | M3 | `TestT20_ExternalModel` | blocked |
| T21 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT21_ReplayExamples`, `TestT21_T51_FreshTestProcess` | verified_offline |
| T22 | M4 | `TestT22_EventDuplicate` | blocked |
| T23 | M2 | `TestT23_VisualGap` | blocked |
| T24 | M2 | `TestT24_Sandbox` | blocked |
| T25 | M4 | `TestT25_RemoteRevision` | blocked |
| T26 | M5 | `TestT26_ReuseIntegrity` | blocked |
| T27 | M5 | `TestT27_FindingLifecycle` | blocked |
| T28 | M5 | `TestT28_Contribution` | blocked |
| T29 | M5 | `TestT29_ProjectMemory` | blocked |
| T30 | M2 | `TestT30_SecretIsolation` | verified_offline |
| T31 | M1 | `TestE2E_T31_StaleInputs` | verified_offline |
| T32 | M6 | `TestT32_CleanInstall` | blocked |
| T33 | M1 | `TestT33_CompoundAudit` | verified_offline |
| T34 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT34_T59_CSVScopeAndPrivacy` | verified_offline |
| T35 | M1 | `TestT35_WeakEvidence`, `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts` | verified_offline |
| T36 | M2 | `TestT36_T41_KnownDefect`, `TestT49_ReplayFullRecheck` | verified_offline |
| T37 | M2 | `TestT37_ReplayBlockerOrder`, `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts` | verified_offline |
| T38 | M4 | `TestT38_MissingSubject` | blocked |
| T39 | M1 | `TestT39_ExistingDefect` | verified_offline |
| T40 | M5 | `TestT40_NewRoute` | blocked |
| T41 | M2 | `TestT41_StubCannotInheritControl`, `TestT36_T41_KnownDefect` | verified_offline |
| T42 | M2 | `TestT42_ReplayRepeatedRead`, `TestT42_T50_RepeatedIndependentSurfaces` | verified_offline |
| T43 | M2 Live | `TestT43_CodexContext` (verified_offline), штатный Codex (Live) | blocked |
| T44 | M2 | `TestT44_HostPrivacy` | verified_offline |
| T45 | M2 | `TestT45_ReplayMembers`, `TestT45_AlternateDirectory` | verified_offline |
| T46 | M4 | `TestT46_CIBuild` | blocked |
| T47 | M1 | `TestE2E_T47_PlanRevision`, `TestContractPlanEdits` | verified_offline |
| T48 | M1 | `TestT48_TargetContext` | verified_offline |
| T49 | M2 | `TestT49_ReplayFullRecheck` | verified_offline |
| T50 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT42_T50_RepeatedIndependentSurfaces` | verified_offline |
| T51 | M2 | `TestT51_GoCache` | blocked |
| T52 | M2 | `TestT52_FixPrompt` | blocked |
| T53 | M2 | `TestT53_EvalMetrics` | blocked |
| T54 | M4 | `TestT54_BundleRevision` | blocked |
| T55 | M2 | `TestT55_FlagProof` | verified_offline |
| T56 | M4 | `TestT56_Mutations` | blocked |
| T57 | M2 | `TestT57_T69_T78_ReplayOrders`, `TestT57_T69_SetNotCount` | verified_offline |
| T58 | M1 | `TestE2E_T58_RequirementsAuthority`, `TestT58_UntrustedCannotPass` | verified_offline |
| T59 | M2 | `TestT59_CrossRowLeak` | blocked |
| T60 | M2 | `TestT60_InvalidComparator` | blocked |
| T61 | M2 | `TestT61_StaticProof` | blocked |
| T62 | M2 | `TestT62_EvaluationMask` | blocked |
| T63 | M2 | `TestT63_RequestReplay`, `TestT63_Cancel`, `TestT63_StdinAndPlan`, `TestT63_RecheckKey` | verified_offline |
| T64 | M2 | `TestT64_HostLabels` | verified_offline |
| T65 | M2 | `TestT65_ContextProbe`, `TestT43_CodexContext` | verified_offline |
| T66 | M4 | `TestT66_OfflineSources` | blocked |
| T67 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT67_StatusAndNull` | verified_offline |
| T68 | M1 | `TestT68_PolicyObligations` | verified_offline |
| T69 | M2 | `TestT57_T69_T78_ReplayOrders`, `TestT57_T69_SetNotCount` | verified_offline |
| T70 | M2 | `TestT70_T71_T72_ReplayWeb`, `TestT70_T71_T72_SeparateVisualAndBehavior` | verified_offline |
| T71 | M2 | `TestT70_T71_T72_ReplayWeb` | verified_offline |
| T72 | M2 | `TestT70_T71_T72_ReplayWeb` | verified_offline |
| T73 | M2 | `TestT73_T74_T75_ReplayLearning`, `TestT73_T74_T75_StateAndIdentity` | verified_offline |
| T74 | M2 | `TestT73_T74_T75_ReplayLearning`, `TestT73_T74_T75_StateAndIdentity` | verified_offline |
| T75 | M2 | `TestT73_T74_T75_ReplayLearning`, `TestT75_WrongBuild`, `TestT75_Applicability` | verified_offline |
| T76 | M2 | `TestT76_AutoSpecialists`, `TestT76_BuiltinRoles`, `TestT76_ScopedQuestions`, `TestT76_ExplainRouting` | verified_offline |
| T77 | M2 | `TestT77_MandatorySecurity`, `TestT77_PlannerOmission`, `TestT77_NoPermittedReviewer` | verified_offline |
| T78 | M2 | `TestT78_ReplayRegistryDrift`, `TestT57_T69_T78_ReplayOrders`, `TestT78_CoreIsolation` | verified_offline |
| T79 | M2 | `TestT79_MonorepoDiscovery` | blocked |
| T80 | M2 | `TestT80_ServiceApproval` | blocked |
| T81 | M2 | `TestT81_OpenAPI` | blocked |
| T82 | M2 | `TestT82_ScenarioTypes` | blocked |
| T83 | M2 | `TestT83_UnknownRoot`, `TestT83_UnknownHTTP`, `TestT83_PublicInterfaceAndMockUI`, `TestT73_T74_T75_ReplayLearning` | verified_offline |
| T84 | M2 | `TestT84_StableRouting`, `TestT84_CoverageAndLimits`, `TestT84_LocalPriority`, `TestT84_Rejections` | verified_offline |
| T85 | M2 | `TestT85_TestRegression` | blocked |
| T86 | M3 | `TestT86_FullCatalog` | blocked |
| T87 | M4 | `TestT87_ExternalCheck` | blocked |
| T88 | M5 | `TestT88_HTMLFeedback` | blocked |

## Дополнительные подслучаи M4

Для каждой строки проверить исправную и дефектную версии, недоступную среду и неверную привязку. Повтор через `make test-e2e test-sandbox`.

| ID | Группа тестов | Дополнительный контроль | Фактический результат |
|---|---|---|---|
| T22 | TestT22_EventDuplicate | Доставка, повтор, корреляция и отказ | Не запускался |
| T22 | TestT22_PostgreSQL | Применение и обратимость миграции, EXPLAIN | Не запускался |
| T22 | TestT22_Performance | Превышение порога и отсутствие порога | Не запускался |
| T23 | TestT23_DesignExport | Версия фрейма Figma, несовместимый PNG и среда браузера | Не запускался |
| T46 | TestT46_CIBuild | Подмена сборки и источника Go JSON или JUnit | Не запускался |
| T54 | TestT54_BundleRevision | Перекрёстные SHA и события двух сервисов | Не запускался |
| T54 | TestT54_APIContract | Совместимость схем отдельно от поведения | Не запускался |
| T87 | TestT87_ExternalCheck | Образ, версия, лишнее сообщение и ошибка адаптера | Не запускался |
