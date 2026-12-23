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
| M3 | verified_offline | 16 ролей, специализации, Matrix, Manual, Hybrid, Budget, квоты, resume и external-json-v1 | `go vet ./...`, `go test ./...`, `go test -race ./...` с оговорками ниже | T06, T16–T20 и T86 прошли. Подтверждённые вызовы при восстановлении не повторяются | Проверить с разрешённым живым адаптером и договорной ценой |
| M4 | blocked | Jira, PR, bundle, OpenAPI, макет, БД, события, нагрузка, CI, мутации и внешний исполнитель | `go vet ./...`, `go test ./...`, `go test -race ./...` с оговорками ниже | CLI и библиотеки проверены офлайн. Нет подтверждения живых источников и OCI, экспорт Figma не подключён | Проверить подслучаи §17 на живых стендах, подключить разрешённый коннектор макетов |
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

## Интеграция M3 и M4 · 23 декабря 2026

Использован локальный Go 1.27.5 для darwin/arm64, `GOPROXY=off`, `GOTOOLCHAIN=local` и `GOCACHE=$PWD/tmp/gocache`. Для тестов применён фильтр `GOFLAGS` из предыдущего раздела. Он исключает старые сценарии, создающие репозитории и коммиты. Новые тесты CLI подменяют Git и транспорт. Тест отмены запускает отдельную копию тестового процесса с потомком.

| Команда | Фактический результат |
|---|---|
| `gofmt -l` по затронутым файлам Go, `git diff --check` | Нет замечаний |
| `GOFLAGS=-mod=readonly go vet ./...` | Код 0 по всем пакетам |
| `go test ./...` | Код 0 с фильтром Git |
| `go test -race ./...` | Код 0 с тем же фильтром, гонок не обнаружено |

В Matrix две роли на двух профилях дали четыре разных задания без оркестратора. Для трёх ролей Auto дал 3, Matrix 6, Hybrid и Manual по 4. Проверены дефицит семейств, отказ Manual до планирования, отложенные задания Budget, пределы провайдера и группы, отказ при неизвестной цене. При двух резервах по 0,60 из 1,00 прошёл один. Три вызова планирования оставили 21 из 24. Повтор старта вернул прежний запуск. После прерывания планирования и ревью подтверждённые ответы восстановлены, неопределённая попытка без явного разрешения не запущена.

У Jira и PR проверены адреса запросов, отсутствие отправляемого тела, подмена источника, смена head, отсутствие поля и ноль удалённых вызовов в `offline`. В пакетах использованы утверждённые критерии и синтетические аттестации CI. Отдельный тест T87 ведёт утверждённую операцию через компиляцию реестра, исполнитель, сохранение и восстановление доказательств. Границы форматов и полномочий записаны в [D-015–D-018](decisions.md#d-015--назначения-и-общий-бюджет).

Для полного повтора при разрешении Git-записи выполнить `GOFLAGS=-mod=readonly go test ./...` и `GOFLAGS=-mod=readonly go test -race ./...`. Для PostgreSQL, CLI и мутаций при доступном Docker и подготовленных образах выполнить `GOFLAGS=-mod=readonly go test -count=1 -v -tags sandbox ./internal/checks/m4 -run Live`. Живые модели, Jira, GitHub и поставщик CI не вызывались. Рабочий сценарий событий требует доверенного проектного `EventStand`. Без него проверка получает `unsupported`.

## Матрица §17

| ID | Этап | Тест | Статус |
|---|---|---|---|
| T01 | M0 | `TestT01_StrictYAML` | verified_offline |
| T02 | M0 | `TestT02_DryRunIsLocal`, `TestT02_LocalFileAndEmptyChanges`, `TestT02_ExportDoesNotModifyCheckout` | verified_offline |
| T03 | M0 | `TestT03_GitScopes`, `TestT03_SourceChanged` | verified_offline |
| T04 | M1 | `TestT04_BlindPacket` | verified_offline |
| T05 | M1 | `TestE2E_T05_OutsideDiff` | verified_offline |
| T06 | M3 | `TestT06_MatrixIsolation` | verified_offline |
| T07 | M1 | `TestT07_AutoProfile` | verified_offline |
| T08 | M1 | `TestE2E_T08_MissingRequirements`, `TestT08_AmbiguousRequirement` | verified_offline |
| T09 | M1 | `TestT09_FindingIdentity` | verified_offline |
| T10 | M1 | `TestT10_PartialBlocker` | verified_offline |
| T11 | M1 | `TestE2E_T11_StableReport` | verified_offline |
| T12 | M2 | `TestT12_CLIResults` | verified_offline |
| T13 | M2 | `TestT13_BillingIsolation`, `TestT13_ProfileAdmission` | verified_offline |
| T14 | M2 | `TestT14_Adjudication` | verified_offline |
| T15 | M2 Live | `TestT15_RecursiveLaunch` (verified_offline), запуск из двух хостов (Live) | blocked |
| T16 | M3 | `TestT16_ProfileModes`, `TestT16_ManualBeforePlanning` | verified_offline |
| T17 | M3 | `TestT17_CostReservation`, `TestT17_UnknownBeforeProbe` | verified_offline |
| T18 | M3 | `TestT18_SharedBudget`, `TestT18_ProcessGroup`, `TestT18_ResumePlanning`, `TestT18_ResumeUnknown` | verified_offline |
| T19 | M3 | `TestT19_KafkaRouting`, `TestT19_RoleCatalog`, `TestT19_Kafka`, `TestT19_StrictRole`, `TestT19_ProjectApproval`, `TestT19_GraphAndFiles` | verified_offline |
| T20 | M3 | `TestT20_ExternalProfile`, `TestT20_NoEndpointFallback`, `TestT20_Protocol`, `TestT20_Admission`, `TestT20_Loopback`, `TestT20_Nonlocal`, `TestT20_Process` | verified_offline |
| T21 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT21_ReplayExamples`, `TestT21_T51_FreshTestProcess` | verified_offline |
| T22 | M4 | `TestT22_Reconcile`, `TestT22_LostTrace`, `TestT22_EventRecovery`, `TestT22_PostgreSQL`, `TestT22_Performance`, `TestT22_T87_PinnedImage` | verified_offline |
| T23 | M2 | `TestT23_DesignManifest`, `TestT23_MissingReference`, `TestT23_NoBrowser`, `TestT23_HostBrowserOptIn`, `TestT23_AmbiguousLocators` | verified_offline |
| T24 | M2 | `TestT24_Sandbox` | blocked |
| T25 | M4 | `TestT25_SourceFailure`, `TestT25_SourceConflicts`, `TestT25_JiraBinding`, `TestT25_PinPR`, `TestT25_BundlePRChanged` | verified_offline |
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
| T38 | M4 | `TestT38_MissingExport`, `TestT38_MissingPR` | verified_offline |
| T39 | M1 | `TestT39_ExistingDefect` | verified_offline |
| T40 | M5 | `TestT40_NewRoute` | blocked |
| T41 | M2 | `TestT41_StubCannotInheritControl`, `TestT36_T41_KnownDefect` | verified_offline |
| T42 | M2 | `TestT42_ReplayRepeatedRead`, `TestT42_T50_RepeatedIndependentSurfaces` | verified_offline |
| T43 | M2 Live | `TestT43_CodexContext` (verified_offline), штатный Codex (Live) | blocked |
| T44 | M2 | `TestT44_HostPrivacy` | verified_offline |
| T45 | M2 | `TestT45_ReplayMembers`, `TestT45_AlternateDirectory` | verified_offline |
| T46 | M4 | `TestT46_TrialRevision`, `TestT46_TrialMerge`, `TestT46_Provenance`, `TestT46_Formats` | verified_offline |
| T47 | M1 | `TestE2E_T47_PlanRevision`, `TestContractPlanEdits` | verified_offline |
| T48 | M1 | `TestT48_TargetContext` | verified_offline |
| T49 | M2 | `TestT49_ReplayFullRecheck` | verified_offline |
| T50 | M2 | `TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`, `TestT42_T50_RepeatedIndependentSurfaces` | verified_offline |
| T51 | M2 | `TestT51_GoCache` | blocked |
| T52 | M2 | `TestT52_FixPrompt` | blocked |
| T53 | M2 | `TestT53_EvalMetrics` | blocked |
| T54 | M4 | `TestT54_ComponentEvidence`, `TestT54_CrossServiceSHA`, `TestT54_Bundle`, `TestT54_BundlePreflight`, `TestT54_CrossService`, `TestT54_APIContract` | verified_offline |
| T55 | M2 | `TestT55_FlagProof` | verified_offline |
| T56 | M4 | `TestT56_Mutations` | verified_offline |
| T57 | M2 | `TestT57_T69_T78_ReplayOrders`, `TestT57_T69_SetNotCount` | verified_offline |
| T58 | M1 | `TestE2E_T58_RequirementsAuthority`, `TestT58_UntrustedCannotPass` | verified_offline |
| T59 | M2 | `TestT59_CrossRowLeak` | blocked |
| T60 | M2 | `TestT60_InvalidComparator` | blocked |
| T61 | M2 | `TestT61_StaticProof` | blocked |
| T62 | M2 | `TestT62_EvaluationMask` | blocked |
| T63 | M2 | `TestT63_RequestReplay`, `TestT63_Cancel`, `TestT63_StdinAndPlan`, `TestT63_RecheckKey` | verified_offline |
| T64 | M2 | `TestT64_HostLabels` | verified_offline |
| T65 | M2 | `TestT65_ContextProbe`, `TestT43_CodexContext` | verified_offline |
| T66 | M4 | `TestT66_PrivacyDispatcher`, `TestT66_JiraSelectedReads`, `TestT66_JiraNoRedirect`, `TestT66_PRNoNetwork`, `TestT66_BundleOffline` | verified_offline |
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
| T86 | M3 | `TestT86_FullCatalog`, `TestT86_Catalog`, `TestT86_NativeAndRestrictions` | verified_offline |
| T87 | M4 | `TestT87_RegistryOperation`, `TestT87_ExternalCLI`, `TestT87_SyntheticCLI` | verified_offline |
| T88 | M5 | `TestT88_HTMLFeedback` | blocked |

## Дополнительные подслучаи M4

Статусы матрицы относятся к основным условиям §17 в офлайн-среде. Для живых интеграций и дополнительных проверок границы указаны отдельно.

| ID | Группа тестов | Дополнительный контроль | Фактический результат |
|---|---|---|---|
| T22 | `TestT22_Reconcile`, `TestT22_LostTrace` | Независимый журнал | verified_offline · вымышленный и чужой тесты отклонены, воспроизведённый дубль сохранён независимо от голосов, потеря измерений обнаружена |
| T22 | `TestT22_EventRecovery` | Повторная доставка и отказ зависимости | verified_offline · проверены единичный эффект, дубль, перезапуск и подмена корреляции на двойнике |
| T22 | `TestT22_PostgreSQL`, `TestT22_T87_PinnedImage` | Миграция, EXPLAIN и откат | verified_offline · обработаны ограничение, неверное восстановление, отсутствие образа, чужие сборка и данные. Живая БД не запускалась |
| T22 | `TestT22_Performance` | Серии измерений и порог | verified_offline · проверены граница, превышение и отсутствие согласованного порога, сбой и подмена сборки |
| T23 | `TestT23_DesignManifest`, `TestT71_IncompatibleReference`, `TestT70_T71_T72_ReplayWeb` | Привязка локального PNG, версия требования, среда и DOM | verified_offline · неверный хеш, выход за корень пакета, несовместимая среда и отсутствие эталона не дают визуального подтверждения. DOM оценён отдельно |
| T23 | Экспорт фрейма Figma | Версия удалённого фрейма и дополнительный браузер | blocked · коннектор Figma не реализован, живой браузер не запускался. Проверен локальный манифест |
| T46 | `TestT46_TrialRevision`, `TestT46_TrialMerge` | Пробное слияние | verified_offline · CLI сохранил head и фактический SHA, чужая ревизия получила `invalid` |
| T46 | `TestT46_Formats`, `TestT46_Provenance` | Go test JSON, JUnit, доверие к файлу и сборке | verified_offline · проверены успех, провал, пропуск, повреждение, недоступность реестра, чужие источник и сборка |
| T54 | `TestT54_ComponentEvidence`, `TestT38_MissingExport` | Два компонента с одинаковым путём | verified_offline · при успешной карточке подтверждённая утечка CSV дала 10. При отсутствии второго PR экспорт получил `not_verified` и запуск дал 20 |
| T54 | `TestT54_CrossServiceSHA`, `TestT54_CrossService`, `TestT22_EventRecovery` | Состав участников, SHA и корреляция | verified_offline · подменённый SHA дал `invalid`, недостающий или лишний участник исключает зачёт. Живой межсервисный стенд не запускался |
| T54 | `TestT54_APIContract`, `TestT81_SnapshotRefs`, `TestT81_InvalidContracts` | Источник OpenAPI | verified_offline · версия и происхождение зафиксированы, ошибки формата и ссылок обнаружены. Сопоставление схем с ответами живого API не проверено |
| T87 | `TestT87_RegistryOperation`, `TestT87_SyntheticCLI`, `TestT87_ExternalCLI` | Контракт CLI и повторное чтение доказательства | verified_offline · проверены успешная запись, дубль и неверный exit, различия потоков, подмены компонента и сборки, неизвестная версия и лишнее сообщение. Сбой адаптера не приписан продукту |
| T87 | `TestT22_T87_PinnedImage`, `TestT87_LiveCLI` | Изоляция и происхождение образа | blocked · привязка образа и отказ при его отсутствии проверены офлайн, живая OCI-проверка не запускалась |
