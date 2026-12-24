# TaskCheck v3.0 · журнал поставки

Срез на 2026-12-24. Статусы учитывают предыдущие проверки из [заметок](notes/) и переданные результаты Claude. Исторические записи ниже описывают состояние на момент соответствующего прогона. Текущая матрица приведена в конце.

| Этап | Статус | Критерии | Команды проверки | Фактический результат | Следующий шаг |
|---|---|---|---|---|---|
| M0 | verified_offline | YAML, доверие, снимок Git, doctor, dry-run | `make build check race` | T01–T03 прошли в M0, T32 повторил локальный план в поставляемом CLI | Повторить на Linux |
| M1 | verified_offline | От тикета до отчёта, очередь, SQLite, план и вердикт | `make test-contracts test-e2e demo` | Проверены служебные и продуктовые коды, источники, обязательства и редакции | Повторить без фильтра Git |
| M2 | blocked | Пять проектов, две модели и оба хоста | `make test-sandbox test-live test-eval` | Контейнеры проверены частично, реальные модели не вызывались | Закрыть T15, T43 и браузер |
| M2.1 | verified_live | contacts и members, повтор, OCI | `make test-backend test-oci-live` | Docker, серверы, HTTP и CSV прошли с тестовым адаптером | Проверить с разрешённой моделью |
| M2.2 | verified_live | Замороженный реестр orders, четыре проекции | `make test-backend test-discovery` | В OCI обнаружена подмена ID, неполный реестр оставляет пробел | Подключить настоящий исполнитель service probe |
| M2.3 | blocked | Два экрана, действие, геометрия и PNG | `make test-web test-browser-live` | Коды 10/0/20 на replay. Chrome не стартовал, OCI-браузера нет | Подготовить браузер и эталоны в согласованной среде |
| M2.4 | verified_live | Learning, один снимок, независимый API, изоляция, Auto | `make test-fullstack test-routing` | Docker подтвердил серверную часть с двумя пользователями. UI остался непроверенным | Повторить с браузером |
| M2.5 | blocked | Обе обёртки, доставка, изоляция, смена оркестратора | `make test-plugins test-host-contracts test-live test-live-review` | Установленные обёртки, вход, каналы задачи и восстановление прошли офлайн. Живые вызовы не разрешены | Проверить фактический транспорт и оба хоста |
| M2.6 | verified_offline | Варианты 0 и A–D | `make test-eval` | 200 основных оценок и 40 дополнительных, [метрики](evaluation.md) сверены | Замерить реальные расходы и качество после разрешения |
| M3 | verified_offline | 16 ролей, специализации, пять режимов, квоты, resume, внешний адаптер | `go test ./...`, `go test -race ./...` | T06, T16–T20 и T86 прошли, подтверждённые вызовы не повторились | Проверить с рабочей локальной моделью |
| M4 | blocked | Источники, несколько репозиториев, расширения исполнителей | `go test ./...`, `go test -tags sandbox -count=1 -v ./internal/checks/m4 -run Live` | T22 частично, T56 и T87 в OCI. Остальные источники на двойниках | Проверить живые источники, события и экспорт дизайна |
| M5 | verified_offline | Повтор, память, статистика, HTML и отзывы | `go test ./...` и overlay ниже | Сверены выборочный и полный повтор, потеря доказательства после purge, CSP и обратная связь | Проверить HTML в браузере и полный жизненный цикл установленным CLI |
| M6 | implemented | Локальные сборки, установка, обновление, схема, удаление, CI и документация | `make dist` дважды, §18.2 с фильтром ниже | Три воспроизводимые сборки. T32 включает make install, обновление и удаление на двойниках, матрица 88/88 | Повторить на обеих архитектурах Linux и в CI |

## Готовность MVP (M2)

**Частично проверен.** [Демо APP-312](../examples/first-run/new-project.md) воспроизводит 10 → 0 → 20. [Orders](../examples/first-run/connected-service.md) сохраняет независимые обязательства для JSON и CSV. Тесты Auto проверяют выбор специалистов по фактам. В [эксперименте](evaluation.md) число ложных приёмок среди 20 дефектных версий составило 5 у A, 2 у B, 2 у C и 0 у D. В D потребовалось 310 вызовов двойника. Нет измерений реальных цен и качества выбора, поэтому по умолчанию остаётся Auto.

Живые результаты Claude от 2026-12-23 относятся к исполнителям. OCI прошёл T24. В Docker `make test-backend` прошёл T21, T34, T35, T37, T45, T49, T50, T57, T67, T69, T78. `make test-fullstack` прошёл T73–T75 для сервера и API. Модель в предметных наборах подменена. Проверка формы, перезагрузки и изображения в браузере остаётся открытой. В M6 эти живые прогоны не повторялись.

- T15 и T43 Live — `blocked`. Для APP-312 добавлен `TestT15_T43_LiveReview` с проверкой отчёта v1, кода вердикта, успешного задания профиля `solo` и лимита 12 вызовов. Сети и входа в CLI нет. После допуска повторить для [обоих CLI](cli-compatibility.md) и проверить [чистые профили хостов](hosts.md) и состав исходящих запросов.
- T70–T72 — `blocked`. В песочнице Chrome закрыл канал CDP при запуске. Диагностика вне неё — `make test-browser-live`, связка со стендом — `TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web`. Для зачёта нужен OCI-браузер. Подготовка JS/TS, воспроизводимое окружение браузера и эталоны для всех архитектур не подтверждены.
- T61 проверяет опровержение на записанном ответе и границу вердикта при проверенном AST-импорте. Правило и выбор активного файла поставляет тест. Универсальный исполнитель статических политик этим не подтверждён. В T80 проба изоляции и очистки использует двойник. Рабочий `service probe` сообщает об отсутствии OCI-исполнителя.

## Готовность полной поставки

**Публикации не было.** Подготовлены [установка и первый запуск](../README.md), [модель доверия](trust-model.md), [диагностика](troubleshooting.md), [локальная модель](local-model.md), [CI](ci.md), [примеры](../examples/), [набор репозиториев](../testdata/m4/bundle.yaml) и [инструкция по исполнителям](new-executor.md). Схемы, роли и промпты встроены. Локальные артефакты — `dist/`. Два последовательных `make dist` дали идентичный `SHA256SUMS`. Все три файла прошли `shasum -a 256 -c SHA256SUMS` из каталога dist.

По результатам Claude живые тесты M4 подтвердили PostgreSQL и производительность в T22, мутации T56 и внешний CLI T87. Повтор дубля события и сверка заявлений с журналом проверены на двойнике. Не проверены реальные Jira, PR, межсервисный стенд, поставщик аттестаций CI и модельный endpoint. Для событий требуется доверенный EventStand. Экспорт Figma не подключён, проверен локальный манифест. Для первой настройки доступны интерактивный `configure`, пресеты и выбор в чате.

Пробелы комплекта §18.1 — нет отдельного `runners/web` с зафиксированным стеком JS/TS, готовых пар утверждённых PNG и отдельного манифеста дизайна. Кадры и манифест в тестах создаются синтетически. Проверки Auto и неизвестного стека есть в коде, отдельные файлы эталонных решений и отчёта о пропусках не поставляются. Зонд контекста в [testdata/providers](../testdata/providers/) использует локальный процесс. Проверки реального облачного транспорта нет.

Для полной приёмки нужны оставшиеся проверки M2, полная серия без исключений и запуск на целевых ОС. GitHub Actions не запускался. Матрица CI охватывает Ubuntu amd64 и macOS arm64. Для Linux arm64 нужен отдельный нативный повтор [команд CI](ci.md), включая T32. Push в origin — `blocked` по условиям задачи, запись Git и сеть исключены.

## Первый запуск из хоста · 24 декабря 2026

Изменение M2.5 и M6 по [D-022](decisions.md) — `verified_offline`. Рабочая среда — macOS arm64, Go 1.27.5 из локального кэша. Сеть отключена. Реальные Claude Code и Codex вызывались только со справкой `--help`.

| Критерий | Проверка | Результат |
|---|---|---|
| Установка из пути с пробелами, стабильная копия, повтор и удаление | `go test -count=1 ./cmd/taskcheck -run TestT32_` | T32 прошёл без хостов и с двумя поддельными CLI. Обе установленные обёртки вызвали собранный TaskCheck из другого каталога, прошли первый выбор и dry-run без taskcheck в PATH |
| Выбор модели, источник задачи, режим checks | `go test -count=1 ./cmd/taskcheck -run 'TestT(15_HostPresets|24_AutoChecks|58_HostCommand)'` | Четыре пресета, 0600, защита старого конфига, обе ветви детектора OCI, файл и stdin, неизменность хеша при recheck и сохранение approved_only в CI. Отдельно в TTY выбран claude с двойником в PATH, создан config.yaml с правами 0600 |
| Доставка, доступ и изоляция | `make test-plugins test-host-contracts`, `go test ./internal/providers` | T15, T43, T44, T63, T64, T65 на двойниках прошли. Проверены приоритет чистого профиля, пониженная изоляция, флаг Claude по справке, защита сводки и status при потере ответа |
| Сборка и статический анализ | `make build fmt-check`, `go vet ./...`, `go vet -tags 'sandbox browser live' ./...` | Без ошибок |
| Офлайн-регрессия | `go test ./...`, `go test -race ./...`, `make test-contracts test-e2e test-plugins test-host-contracts test-discovery test-routing test-eval demo` | Прошли с фильтром M6. Демо в `tmp/taskcheck-install-demo/examples/reports` воспроизвело 10 → 0 → 20 |

Из-за запрета операций записи Git для тестов использован `GOFLAGS="-mod=readonly -skip=$skip"` с выражением из раздела «Проверка M6» ниже. В частях discovery и routing для cmd/taskcheck после фильтра нет тестов. Полный повтор без ограничений — те же команды с `GOFLAGS=-mod=readonly`. Для демо путь к примерам перенаправлен через `CURDIR` в tmp.

Следующий шаг для T15 и T43 Live — `blocked`. После разрешения проверить [валидацию и загрузку плагинов](hosts.md), реальный CLI-вход, исходящий контекст и запуск по [инструкции совместимости](cli-compatibility.md). Docker Engine и живые модели в этой проверке не использовались. Песочница отклонила переименование папки configure и создание псевдонимов PATH клиентом Codex с сообщением `Operation not permitted`. Навыки setup написаны заново, прежние файлы навыков удалены. Справка Codex прочитана без псевдонимов.

## Проверка T15/T43 Live · 23 декабря 2026

Офлайн на Go 1.27.5 прошли `make fmt-check`, `go vet ./...`, `go vet -tags live ./cmd/taskcheck`, `config validate` для обоих адаптеров и сверка матрицы. Команды `go test -skip "$skip" ./...` и `go test -race -skip "$skip" ./...` прошли с фильтром M6 ниже из-за запрета записи в Git.

Без `TASKCHECK_LIVE` команда `go test -tags live -v -run TestT15_T43_LiveReview ./cmd/taskcheck` показала SKIP до подготовки репозитория. Цель `make test-live-review` вернула 2, с `ALLOW_SKIP=1` вернула 0. Команды для живого повтора приведены в матрице.

## Проверка M6 · 23 декабря 2026

Go 1.27.5 из локального кэша, darwin/arm64, `GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=readonly` и `GOCACHE=$PWD/tmp/gocache`. Результаты M6 относятся к этому окружению.

| Команда | Фактический результат |
|---|---|
| `make build fmt-check`, `go vet ./...`, `go vet -tags 'sandbox browser' ./...` | Код 0. Сборка без cgo, форматирование чистое |
| `go test -count=1 -skip "$skip" ./...`, `go test -race -count=1 -skip "$skip" ./...` | Код 0 с указанным ниже исключением. Гонок не обнаружено |
| `go test -count=1 ./cmd/taskcheck ./internal/store -run T32` | Сборка из пути с пробелами, чистая установка и обновление, оба профиля, doctor и локальный план без обоих CLI, протокол external с двойником, удаление с сохранением и очисткой. Схема 2 → 3 сохранила запись, повторное открытие успешно, версия 4 отклонена |
| `go test -count=1 ./internal/delivery` | Сверены все имена матрицы по AST, конфигурации, временная роль, правка плана, хеши и цитаты набора критериев |
| `make test-contracts test-plugins test-host-contracts test-eval demo` | Код 0. Воспроизведены [три отчёта](../examples/reports/), серия eval и офлайн-контракты |
| `make test-e2e test-discovery test-routing GOFLAGS="-mod=readonly -skip=$skip"` | Код 0 с фильтром. Прошли replay и библиотеки. В CLI-частях discovery и routing после фильтра не осталось тестов |
| `go test -overlay=testdata/m5/overlay.json ./cmd/taskcheck -run '^TestT(26\|88)_M5'` | Код 0 для обоих обработчиков M5 |
| `env -u TASKCHECK_LIVE make test-live` | SKIP с причиной, код Make 2. С `ALLOW_SKIP=1` код 0. Вызовов провайдера не было |
| `make -n test-sandbox test-oci-live test-browser-live` | Проверены команды для всех наборов без запуска контейнеров и браузера |

При повторе демо все три Markdown совпали побайтно. В JSON различалось только поле `input_digest`. В него входит привязка к временному каталогу проекта. Снимки, наблюдения, коды и вердикты совпали. В дистрибутив эти отчёты не включены.

Исключены тесты, создающие временные Git-репозитории и коммиты. Статусы этих сценариев опираются на предыдущие прогоны. Для повтора без ограничений выполните `go test ./...`, `go test -race ./...` и `make test-e2e test-discovery test-routing` с исходным `GOFLAGS=-mod=readonly`.

```sh
skip='^(TestE2E_T.*|TestT02_.*|TestLocalDiscovery|TestT03_GitScopes|TestT03_SourceChanged|TestT78_SeparateHistories|TestT36_T41_TestChanges|TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts|TestT45_Members|TestT57_T69_Orders|TestT70_T71_T72_WebAssets|TestT73_T74_T75_Learning|TestT76_ExplainRouting|TestT77_NoPermittedReviewer)$'
```

Песочница запретила запись служебного stat-кэша Go, создание псевдонимов PATH в Codex и удаление пустого каталога `internal/deps` с сообщением `Operation not permitted`. Сборка и справка завершились штатно. Файлов заглушки нет, пустой каталог оставлен. Права не менялись.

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

В таблице указаны пакеты относительно корня модуля. Проверка соответствия — `go test -count=1 ./internal/delivery -run TestAcceptanceMatrix`. Первая команда повторяет офлайн-часть. Остальные команды запускают профильные проверки. Для T15 и T43 после отдельного разрешения доступны диагностика и полный `review` APP-312 с одним провайдером. Полная процедура описана в [совместимости CLI](cli-compatibility.md) и [инструкции для хостов](hosts.md).

Статус относится к проверенному сценарию с оговорками выше. Для T22 живые данные относятся только к PostgreSQL и производительности, для T73–T75 к серверу и API. Строки со статусом blocked имеют офлайн-покрытие. Тесты с тегами перечислены для трассировки. Само присутствие имени не означает успешного запуска. Дополнительные наборы повторяются отдельно в подготовленной среде через `go test -tags sandbox -count=1 -v ./internal/checks -run Live`, `go test -tags sandbox -timeout 30m -count=1 -v ./internal/eval -run TestT53_T78_Sandbox` и `TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags 'sandbox browser' -count=1 -v ./internal/checks -run LiveBrowser`. Для реестра всех отчётов APP-312 выполните `make demo`.

| ID | Этап | Пакет и тесты | Статус | Повтор |
|---|---|---|---|---|
| T01 | M0 | `internal/config.TestT01_StrictYAML` | verified_offline | `go test -count=1 ./... -run T01_` |
| T02 | M0 | `cmd/taskcheck.TestT02_DryRunIsLocal`<br>`cmd/taskcheck.TestT02_ExportDoesNotModifyCheckout`<br>`cmd/taskcheck.TestT02_LocalFileAndEmptyChanges` | verified_offline | `go test -count=1 ./... -run T02_` |
| T03 | M0 | `internal/snapshot.TestT03_GitScopes`<br>`internal/snapshot.TestT03_SourceChanged` | verified_offline | `go test -count=1 ./... -run T03_` |
| T04 | M1 | `internal/app.TestT04_BlindPacket` | verified_offline | `go test -count=1 ./... -run T04_` |
| T05 | M1 | `cmd/taskcheck.TestE2E_T05_OutsideDiff` | verified_offline | `go test -count=1 ./... -run T05_` |
| T06 | M3 | `cmd/taskcheck.TestT06_MatrixIsolation` | verified_offline | `go test -count=1 ./... -run T06_` |
| T07 | M1 | `internal/app.TestT07_AutoProfile` | verified_offline | `go test -count=1 ./... -run T07_` |
| T08 | M1 | `cmd/taskcheck.TestE2E_T08_MissingRequirements`<br>`internal/app.TestT08_AmbiguousRequirement` | verified_offline | `go test -count=1 ./... -run T08_` |
| T09 | M1 | `internal/findings.TestT09_FindingIdentity` | verified_offline | `go test -count=1 ./... -run T09_` |
| T10 | M1 | `internal/verdict.TestT10_PartialBlocker` | verified_offline | `go test -count=1 ./... -run T10_` |
| T11 | M1 | `cmd/taskcheck.TestE2E_T11_StableReport` | verified_offline | `go test -count=1 ./... -run T11_` |
| T12 | M2 | `internal/providers.TestT12_CLIResults` | verified_offline | `go test -count=1 ./... -run T12_` |
| T13 | M2 | `cmd/taskcheck.TestT13_ProfileAdmission`<br>`internal/providers.TestT13_BillingIsolation` | verified_offline | `go test -count=1 ./... -run T13_` |
| T14 | M2 | `internal/app.TestT14_Adjudication` | verified_offline | `go test -count=1 ./... -run T14_` |
| T15 | M2 | `cmd/taskcheck.TestT15_HostPresets`<br>`cmd/taskcheck.TestT15_RecursiveLaunch`<br>`cmd/taskcheck.TestT15_T43_LiveReview`<br>`internal/hostplugin.TestT15_HostLaunch`<br>`internal/hostplugin.TestT15_HostSetupAndText`<br>`internal/hostplugin.TestT15_PluginMetadata`<br>`internal/hostplugin.TestT15_Plugins` | blocked | `go test -count=1 ./... -run T15_`<br>`TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live`<br>`TASKCHECK_LIVE=1 make test-live-review` |
| T16 | M3 | `cmd/taskcheck.TestT16_ManualBeforePlanning`<br>`internal/routing.TestT16_ProfileModes` | verified_offline | `go test -count=1 ./... -run T16_` |
| T17 | M3 | `cmd/taskcheck.TestT17_UnknownBeforeProbe`<br>`internal/store.TestT17_CostReservation` | verified_offline | `go test -count=1 ./... -run T17_` |
| T18 | M3 | `cmd/taskcheck.TestT18_ResumePlanning`<br>`cmd/taskcheck.TestT18_ResumeUnknown`<br>`cmd/taskcheck.TestT18_SharedBudget`<br>`internal/runner.TestT18_ProcessGroup` | verified_offline | `go test -count=1 ./... -run T18_` |
| T19 | M3 | `cmd/taskcheck.TestT19_RoleCatalog`<br>`internal/app.TestT19_KafkaRouting`<br>`internal/roles.TestT19_GraphAndFiles`<br>`internal/roles.TestT19_Kafka`<br>`internal/roles.TestT19_ProjectApproval`<br>`internal/roles.TestT19_StrictRole` | verified_offline | `go test -count=1 ./... -run T19_` |
| T20 | M3 | `cmd/taskcheck.TestT20_ExternalProfile`<br>`cmd/taskcheck.TestT20_NoEndpointFallback`<br>`internal/providers/external.TestT20_Admission`<br>`internal/providers/external.TestT20_Loopback`<br>`internal/providers/external.TestT20_Nonlocal`<br>`internal/providers/external.TestT20_Process`<br>`internal/providers/external.TestT20_Protocol` | verified_offline | `go test -count=1 ./... -run T20_` |
| T21 | M2 | `cmd/taskcheck.TestT21_ReplayExamples`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`internal/checks.TestT21_SeparateAuthorizedSession`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT21_T51_FreshTestProcess`<br>`internal/checks.TestT21_TrustedProbeBuild`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_live | `go test -count=1 ./... -run T21_`<br>`make test-backend` |
| T22 | M4 | `internal/checks/m4.TestT22_EventRecovery`<br>`internal/checks/m4.TestT22_LivePerformance`<br>`internal/checks/m4.TestT22_LivePostgreSQL`<br>`internal/checks/m4.TestT22_LostTrace`<br>`internal/checks/m4.TestT22_Performance`<br>`internal/checks/m4.TestT22_PostgreSQL`<br>`internal/checks/m4.TestT22_Reconcile`<br>`internal/checks/m4.TestT22_T87_PinnedImage` | verified_live | `go test -count=1 ./... -run T22_`<br>`go test -count=1 -v -tags sandbox ./internal/checks/m4 -run Live` |
| T23 | M2 | `cmd/taskcheck.TestT23_DesignManifest`<br>`internal/browser.TestT23_AmbiguousLocators`<br>`internal/browser.TestT23_HostBrowserOptIn`<br>`internal/checks.TestT23_NoBrowser`<br>`internal/imgcmp.TestT23_MissingReference` | verified_offline | `go test -count=1 ./... -run T23_` |
| T24 | M2 | `cmd/taskcheck.TestT24_AutoChecks`<br>`internal/gobuild.TestT24_BuildLinuxBinaries`<br>`internal/gobuild.TestT24_PrivateBuild`<br>`internal/gobuild.TestT24_RejectHostInputs`<br>`internal/gobuild.TestT24_RejectUnsafeInputs`<br>`internal/sandbox.TestT24_HardenedSpec`<br>`internal/sandbox.TestT24_InterruptedStart`<br>`internal/sandbox.TestT24_StopAndReap`<br>`internal/sandbox/dockerapi.TestT24_DockerProtocol`<br>`internal/sandbox/dockerapi.TestT24_ReapOnlyOwnedResources`<br>`internal/sandbox/dockerapi.TestT24_RejectForeignNetwork`<br>`internal/sandbox/dockerapi.TestT24_T51_LiveScratch`<br>`internal/sandbox/dockerapi.TestT24_Version` | verified_live | `go test -count=1 ./... -run T24_`<br>`make test-oci-live` |
| T25 | M4 | `cmd/taskcheck.TestT25_SourceConflicts`<br>`cmd/taskcheck.TestT25_SourceFailure`<br>`internal/snapshot.TestT25_BundlePRChanged`<br>`internal/source/jira.TestT25_JiraBinding`<br>`internal/source/pr.TestT25_PinPR` | verified_offline | `go test -count=1 ./... -run T25_` |
| T26 | M5 | `cmd/taskcheck.TestT26_M5Review`<br>`internal/recheck.TestT26_ReplacedTicket`<br>`internal/recheck.TestT26_ReuseIntegrity`<br>`internal/recheck.TestT26_SelectiveMatchesFull`<br>`internal/recheck.TestT26_TransitiveContract` | verified_offline | `go test -count=1 ./... -run T26_`<br>`go test -overlay=testdata/m5/overlay.json ./cmd/taskcheck -run T26_M5` |
| T27 | M5 | `internal/recheck.TestT27_FindingLifecycle` | verified_offline | `go test -count=1 ./... -run T27_` |
| T28 | M5 | `internal/memory.TestT28_FeedbackScope`<br>`internal/stats.TestT28_Contribution` | verified_offline | `go test -count=1 ./... -run T28_` |
| T29 | M5 | `internal/memory.TestT29_ProjectMemory`<br>`internal/memory.TestT29_Purge` | verified_offline | `go test -count=1 ./... -run T29_` |
| T30 | M2 | `cmd/taskcheck.TestT30_SecretIsolation` | verified_offline | `go test -count=1 ./... -run T30_` |
| T31 | M1 | `cmd/taskcheck.TestE2E_T31_StaleInputs` | verified_offline | `go test -count=1 ./... -run T31_` |
| T32 | M6 | `cmd/taskcheck.TestT32_CleanInstall`<br>`internal/store.TestT32_StateMigration` | verified_offline | `go test -count=1 ./... -run T32_` |
| T33 | M1 | `internal/app.TestT33_CompoundAudit` | verified_offline | `go test -count=1 ./... -run T33_` |
| T34 | M2 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`internal/checks.TestT34_T59_CSVScopeAndPrivacy`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts`<br>`internal/scenario.TestT34_CSVColumnAndKey`<br>`internal/scenario.TestT34_PhoneDigits` | verified_live | `go test -count=1 ./... -run T34_`<br>`make test-backend` |
| T35 | M1 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`internal/verdict.TestT35_WeakEvidence` | verified_live | `go test -count=1 ./... -run T35_`<br>`make test-backend` |
| T36 | M2 | `internal/checks.TestT36_T41_KnownDefect`<br>`internal/checks.TestT36_T51_Live`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts`<br>`internal/demo.TestT36_T41_TestChanges` | verified_offline | `go test -count=1 ./... -run T36_` |
| T37 | M2 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`cmd/taskcheck.TestT37_ReplayBlockerOrder` | verified_live | `go test -count=1 ./... -run T37_`<br>`make test-backend` |
| T38 | M4 | `cmd/taskcheck.TestT38_MissingExport`<br>`internal/snapshot.TestT38_MissingPR` | verified_offline | `go test -count=1 ./... -run T38_` |
| T39 | M1 | `internal/verdict.TestT39_ExistingDefect` | verified_offline | `go test -count=1 ./... -run T39_` |
| T40 | M5 | `internal/recheck.TestT40_NewRoute` | verified_offline | `go test -count=1 ./... -run T40_` |
| T41 | M2 | `internal/checks.TestT36_T41_KnownDefect`<br>`internal/checks.TestT41_StubCannotInheritControl`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts`<br>`internal/demo.TestT36_T41_TestChanges` | verified_offline | `go test -count=1 ./... -run T41_` |
| T42 | M2 | `cmd/taskcheck.TestT42_ReplayRepeatedRead`<br>`internal/checks.TestT42_T50_RepeatedIndependentSurfaces`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_offline | `go test -count=1 ./... -run T42_` |
| T43 | M2 | `cmd/taskcheck.TestT15_T43_LiveReview`<br>`internal/providers.TestT43_CodexContext`<br>`internal/providers.TestT43_OwnerProfile` | blocked | `go test -count=1 ./... -run T43_`<br>`TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live`<br>`TASKCHECK_LIVE=1 TASKCHECK_LIVE_ADAPTER=codex-cli make test-live-review` |
| T44 | M2 | `cmd/taskcheck.TestT44_HostPrivacy`<br>`cmd/taskcheck.TestT44_HostReason`<br>`internal/hostplugin.TestT44_HostPrivacy` | verified_offline | `go test -count=1 ./... -run T44_` |
| T45 | M2 | `cmd/taskcheck.TestT45_ReplayMembers`<br>`cmd/taskcheck.TestT45_SandboxBackendMembers`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT45_AlternateDirectory`<br>`internal/demo.TestT45_Members` | verified_live | `go test -count=1 ./... -run T45_`<br>`make test-backend` |
| T46 | M4 | `cmd/taskcheck.TestT46_TrialRevision`<br>`internal/source/ci.TestT46_Formats`<br>`internal/source/ci.TestT46_Provenance`<br>`internal/source/ci.TestT46_TrialMerge` | verified_offline | `go test -count=1 ./... -run T46_` |
| T47 | M1 | `cmd/taskcheck.TestE2E_T47_PlanRevision` | verified_offline | `go test -count=1 ./... -run T47_` |
| T48 | M1 | `internal/app.TestT48_TargetContext` | verified_offline | `go test -count=1 ./... -run T48_` |
| T49 | M2 | `cmd/taskcheck.TestT49_ReplayFullRecheck`<br>`cmd/taskcheck.TestT49_SandboxBackendRecheck` | verified_live | `go test -count=1 ./... -run T49_`<br>`make test-backend` |
| T50 | M2 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`internal/checks.TestT42_T50_RepeatedIndependentSurfaces`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_live | `go test -count=1 ./... -run T50_`<br>`make test-backend` |
| T51 | M2 | `internal/checks.TestT21_T51_FreshTestProcess`<br>`internal/checks.TestT36_T51_Live`<br>`internal/gobuild.TestT51_TestBinaryFrames`<br>`internal/gobuild.TestT51_TestJSON`<br>`internal/sandbox/dockerapi.TestT24_T51_LiveScratch` | verified_offline | `go test -count=1 ./... -run T51_` |
| T52 | M2 | `internal/report.TestT52_CandidateEvidence`<br>`internal/report.TestT52_EvidenceAndFacts`<br>`internal/report.TestT52_FixPrompt`<br>`internal/report.TestT52_Selection` | verified_offline | `go test -count=1 ./... -run T52_` |
| T53 | M2 | `internal/demo.TestT53_T78_Pairs`<br>`internal/eval.TestT53_AppEngineReplay`<br>`internal/eval.TestT53_ChallengeAndArbitration`<br>`internal/eval.TestT53_LiveAdmission`<br>`internal/eval.TestT53_LiveContracts`<br>`internal/eval.TestT53_ManualMetrics`<br>`internal/eval.TestT53_StrictSuiteAndSeed`<br>`internal/eval.TestT53_T78_Sandbox`<br>`internal/eval.TestT53_T78_Series` | verified_offline | `go test -count=1 ./... -run T53_`<br>`make test-eval` |
| T54 | M4 | `cmd/taskcheck.TestT54_APIContract`<br>`cmd/taskcheck.TestT54_ComponentEvidence`<br>`cmd/taskcheck.TestT54_CrossServiceSHA`<br>`internal/snapshot.TestT54_BundlePreflight`<br>`internal/snapshot.TestT54_Bundle`<br>`internal/snapshot.TestT54_CrossService` | verified_offline | `go test -count=1 ./... -run T54_` |
| T55 | M2 | `internal/checks.TestT55_FlagProof`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_offline | `go test -count=1 ./... -run T55_` |
| T56 | M4 | `internal/checks/m4.TestT56_LiveMutation`<br>`internal/checks/m4.TestT56_Mutations` | verified_live | `go test -count=1 ./... -run T56_`<br>`go test -count=1 -v -tags sandbox ./internal/checks/m4 -run Live` |
| T57 | M2 | `cmd/taskcheck.TestT57_T69_T78_ReplayOrders`<br>`cmd/taskcheck.TestT57_T69_T78_SandboxBackendOrders`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT57_T69_SetNotCount`<br>`internal/demo.TestT57_T69_Orders` | verified_live | `go test -count=1 ./... -run T57_`<br>`make test-backend` |
| T58 | M1 | `cmd/taskcheck.TestE2E_T58_RequirementsAuthority`<br>`cmd/taskcheck.TestT58_HostCommand`<br>`internal/verdict.TestT58_UntrustedCannotPass` | verified_offline | `go test -count=1 ./... -run T58_` |
| T59 | M2 | `internal/checks.TestT34_T59_CSVScopeAndPrivacy`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_offline | `go test -count=1 ./... -run T59_` |
| T60 | M2 | `internal/checks.TestT60_BadComparator` | verified_offline | `go test -count=1 ./... -run T60_` |
| T61 | M2 | `internal/app.TestT61_ActiveImport`<br>`internal/app.TestT61_StaticProof` | verified_offline | `go test -count=1 ./... -run T61_` |
| T62 | M2 | `internal/eval.TestT62_MandatoryStages`<br>`internal/eval.TestT62_ReviewRejectsMask`<br>`internal/eval.TestT62_WorkingAudit` | verified_offline | `go test -count=1 ./... -run T62_` |
| T63 | M2 | `cmd/taskcheck.TestT63_Cancel`<br>`cmd/taskcheck.TestT63_RecheckKey`<br>`cmd/taskcheck.TestT63_RequestReplay`<br>`cmd/taskcheck.TestT63_StdinAndPlan`<br>`internal/hostplugin.TestT63_RequestReplay` | verified_offline | `go test -count=1 ./... -run T63_` |
| T64 | M2 | `internal/hostplugin.TestT64_HostExit`<br>`internal/hostplugin.TestT64_HostLabels`<br>`internal/verdict.TestT64_HostLabels` | verified_offline | `go test -count=1 ./... -run T64_` |
| T65 | M2 | `internal/providers.TestT65_ContextProbe` | verified_offline | `go test -count=1 ./... -run T65_` |
| T66 | M4 | `cmd/taskcheck.TestT66_PrivacyDispatcher`<br>`internal/snapshot.TestT66_BundleOffline`<br>`internal/source/jira.TestT66_JiraNoRedirect`<br>`internal/source/jira.TestT66_JiraSelectedReads`<br>`internal/source/pr.TestT66_PRNoNetwork` | verified_offline | `go test -count=1 ./... -run T66_` |
| T67 | M2 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`internal/checks.TestT67_StatusAndNull`<br>`internal/demo.TestT21_T34_T36_T41_T42_T50_T55_T59_T67_Contacts` | verified_live | `go test -count=1 ./... -run T67_`<br>`make test-backend` |
| T68 | M1 | `internal/verdict.TestT68_PolicyObligations` | verified_offline | `go test -count=1 ./... -run T68_` |
| T69 | M2 | `cmd/taskcheck.TestT57_T69_T78_ReplayOrders`<br>`cmd/taskcheck.TestT57_T69_T78_SandboxBackendOrders`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT57_T69_SetNotCount`<br>`internal/demo.TestT57_T69_Orders` | verified_live | `go test -count=1 ./... -run T69_`<br>`make test-backend` |
| T70 | M2 | `cmd/taskcheck.TestT70_T71_T72_ReplayWeb`<br>`cmd/taskcheck.TestT70_T71_T72_SandboxWeb`<br>`internal/browser.TestT70_ClippingAndHitTest`<br>`internal/browser.TestT70_HostChrome`<br>`internal/browser.TestT70_OriginAndNetworkLog`<br>`internal/browser.TestT70_PipeFraming`<br>`internal/browser.TestT70_PipeWrite`<br>`internal/checks.TestT70_T71_LiveBrowser`<br>`internal/checks.TestT70_T71_T72_SeparateVisualAndBehavior`<br>`internal/demo.TestT70_T71_T72_WebAssets`<br>`internal/imgcmp.TestT70_Antialiasing`<br>`internal/imgcmp.TestT70_Pixelmatch` | blocked | `go test -count=1 ./... -run T70_`<br>`make test-web` |
| T71 | M2 | `cmd/taskcheck.TestT70_T71_T72_ReplayWeb`<br>`cmd/taskcheck.TestT70_T71_T72_SandboxWeb`<br>`internal/browser.TestT71_UnstableFrameKeepsGeometry`<br>`internal/checks.TestT70_T71_LiveBrowser`<br>`internal/checks.TestT70_T71_T72_SeparateVisualAndBehavior`<br>`internal/demo.TestT70_T71_T72_WebAssets`<br>`internal/imgcmp.TestT71_IncompatibleReference` | blocked | `go test -count=1 ./... -run T71_`<br>`make test-web` |
| T72 | M2 | `cmd/taskcheck.TestT70_T71_T72_ReplayWeb`<br>`cmd/taskcheck.TestT70_T71_T72_SandboxWeb`<br>`internal/browser.TestT72_VisualMatchIndependentOfList`<br>`internal/checks.TestT70_T71_T72_SeparateVisualAndBehavior`<br>`internal/demo.TestT70_T71_T72_WebAssets` | blocked | `go test -count=1 ./... -run T72_`<br>`make test-web` |
| T73 | M2 | `cmd/taskcheck.TestT73_T74_T75_ReplayLearning`<br>`cmd/taskcheck.TestT73_T74_T75_SandboxFullstackLearning`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT73_T74_T75_StateAndIdentity`<br>`internal/demo.TestT73_T74_T75_Learning` | verified_live | `go test -count=1 ./... -run T73_`<br>`make test-fullstack` |
| T74 | M2 | `cmd/taskcheck.TestT73_T74_T75_ReplayLearning`<br>`cmd/taskcheck.TestT73_T74_T75_SandboxFullstackLearning`<br>`internal/checks.TestT21_T45_T57_T69_T73_T74_Live`<br>`internal/checks.TestT73_T74_T75_StateAndIdentity`<br>`internal/demo.TestT73_T74_T75_Learning` | verified_live | `go test -count=1 ./... -run T74_`<br>`make test-fullstack` |
| T75 | M2 | `cmd/taskcheck.TestT73_T74_T75_ReplayLearning`<br>`cmd/taskcheck.TestT73_T74_T75_SandboxFullstackLearning`<br>`internal/checks.TestT73_T74_T75_StateAndIdentity`<br>`internal/checks.TestT75_WrongBuild`<br>`internal/demo.TestT73_T74_T75_Learning`<br>`internal/evidence.TestT75_Applicability` | verified_live | `go test -count=1 ./... -run T75_`<br>`make test-fullstack` |
| T76 | M2 | `cmd/taskcheck.TestT76_ExplainRouting`<br>`internal/routing.TestT76_AutoSpecialists`<br>`internal/routing.TestT76_BuiltinRoles`<br>`internal/routing.TestT76_ScopedQuestions` | verified_offline | `go test -count=1 ./... -run T76_` |
| T77 | M2 | `cmd/taskcheck.TestT77_NoPermittedReviewer`<br>`internal/routing.TestT77_MandatorySecurity`<br>`internal/routing.TestT77_PlannerOmission` | verified_offline | `go test -count=1 ./... -run T77_` |
| T78 | M2 | `cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_ReplayContacts`<br>`cmd/taskcheck.TestT21_T34_T35_T37_T50_T67_T78_SandboxBackendContacts`<br>`cmd/taskcheck.TestT57_T69_T78_ReplayOrders`<br>`cmd/taskcheck.TestT57_T69_T78_SandboxBackendOrders`<br>`cmd/taskcheck.TestT78_ReplayRegistryDrift`<br>`internal/demo.TestT53_T78_Pairs`<br>`internal/demo.TestT78_CoreIsolation`<br>`internal/demo.TestT78_Modules`<br>`internal/demo.TestT78_SeparateHistories`<br>`internal/eval.TestT53_T78_Sandbox`<br>`internal/eval.TestT53_T78_Series`<br>`internal/eval.TestT78_RegistryAndPairIsolation` | verified_live | `go test -count=1 ./... -run T78_`<br>`make test-backend` |
| T79 | M2 | `internal/demo.TestT79_T81_T83_Manifests`<br>`internal/discovery.TestT79_Excluded`<br>`internal/discovery.TestT79_Monorepo`<br>`internal/discovery.TestT79_SharedModule` | verified_offline | `go test -count=1 ./... -run T79_` |
| T80 | M2 | `cmd/taskcheck.TestE2E_T80_ServiceOnboarding`<br>`internal/discovery.TestT80_DraftChoice`<br>`internal/registry.TestT80_Approval`<br>`internal/registry.TestT80_Probe`<br>`internal/registry.TestT80_RejectInvalid` | verified_offline | `go test -count=1 ./... -run T80_` |
| T81 | M2 | `internal/demo.TestT79_T81_T83_Manifests`<br>`internal/openapi.TestT81_InvalidContracts`<br>`internal/openapi.TestT81_SnapshotRefs` | verified_offline | `go test -count=1 ./... -run T81_` |
| T82 | M2 | `internal/scenario.TestT82_ActorsAndShortAction`<br>`internal/scenario.TestT82_CollectionComparison`<br>`internal/scenario.TestT82_NullAndExactValues`<br>`internal/scenario.TestT82_OrdersAndDigest`<br>`internal/scenario.TestT82_Reject`<br>`internal/scenario.TestT82_ResolveAndEvaluate`<br>`internal/scenario.TestT82_TicketThreshold` | verified_offline | `go test -count=1 ./... -run T82_` |
| T83 | M2 | `internal/demo.TestT79_T81_T83_Manifests`<br>`internal/discovery.TestT83_UnknownRoot`<br>`internal/registry.TestT83_UnknownHTTP`<br>`internal/scenario.TestT83_PublicInterfaceAndMockUI` | verified_offline | `go test -count=1 ./... -run T83_` |
| T84 | M2 | `internal/routing.TestT84_CoverageAndLimits`<br>`internal/routing.TestT84_LocalPriority`<br>`internal/routing.TestT84_Rejections`<br>`internal/routing.TestT84_StableRouting` | verified_offline | `go test -count=1 ./... -run T84_` |
| T85 | M2 | `internal/checks/testdiff.TestT85_GoAndTypeScript` | verified_offline | `go test -count=1 ./... -run T85_` |
| T86 | M3 | `internal/app.TestT86_FullCatalog`<br>`internal/roles.TestT86_Catalog`<br>`internal/roles.TestT86_NativeAndRestrictions` | verified_offline | `go test -count=1 ./... -run T86_` |
| T87 | M4 | `internal/app.TestT87_RegistryOperation`<br>`internal/checks/m4.TestT22_T87_PinnedImage`<br>`internal/checks/m4.TestT87_ExternalCLI`<br>`internal/checks/m4.TestT87_LiveCLI`<br>`runners/fixtures/cli.TestT87_SyntheticCLI` | verified_live | `go test -count=1 ./... -run T87_`<br>`go test -count=1 -v -tags sandbox ./internal/checks/m4 -run Live` |
| T88 | M5 | `cmd/taskcheck.TestT88_M5Handlers`<br>`internal/feedback.TestT88_FeedbackValidation`<br>`internal/feedback.TestT88_Feedback`<br>`internal/report.TestT88_HTMLFeedback`<br>`internal/report.TestT88_ReleasedVisual` | verified_offline | `go test -count=1 ./... -run T88_`<br>`go test -overlay=testdata/m5/overlay.json ./cmd/taskcheck -run T88_M5` |

## Дополнительные подслучаи M4

Дополнительные результаты сгруппированы по подслучаям. Источники — [исполнители](notes/m4-executors.md), [интеграции](notes/m4-sources.md) и результаты живых прогонов Claude.

| ID | Группа тестов | Дополнительный контроль | Фактический результат |
|---|---|---|---|
| T22 | `TestT22_Reconcile`, `TestT22_LostTrace` | Независимый журнал | verified_offline · вымышленный и чужой тесты отклонены, воспроизведённый дубль сохранён независимо от голосов, потеря измерений обнаружена |
| T22 | `TestT22_EventRecovery` | Повторная доставка и отказ зависимости | verified_offline · проверены единичный эффект, дубль, перезапуск и подмена корреляции на двойнике |
| T22 | `TestT22_PostgreSQL`, `TestT22_T87_PinnedImage` | Миграция, EXPLAIN и откат | verified_live · TestT22_LivePostgreSQL прошёл. Отсутствие образа и подмены проверены офлайн |
| T22 | `TestT22_Performance` | Серии измерений и порог | verified_live · TestT22_LivePerformance прошёл. Границы, отсутствие порога и подмена сборки проверены офлайн |
| T23 | `TestT23_DesignManifest`, `TestT71_IncompatibleReference`, `TestT70_T71_T72_ReplayWeb` | Привязка локального PNG, версия требования, среда и DOM | verified_offline · неверный хеш, выход за корень пакета, несовместимая среда и отсутствие эталона не дают визуального подтверждения. DOM оценён отдельно |
| T23 | Экспорт фрейма Figma | Версия удалённого фрейма и дополнительный браузер | blocked · коннектор Figma не реализован, живой браузер не запускался. Проверен локальный манифест |
| T46 | `TestT46_TrialRevision`, `TestT46_TrialMerge` | Пробное слияние | verified_offline · CLI сохранил head и фактический SHA, чужая ревизия получила `invalid` |
| T46 | `TestT46_Formats`, `TestT46_Provenance` | Go test JSON, JUnit, доверие к файлу и сборке | verified_offline · проверены успех, провал, пропуск, повреждение, недоступность реестра, чужие источник и сборка |
| T54 | `TestT54_ComponentEvidence`, `TestT38_MissingExport` | Два компонента с одинаковым путём | verified_offline · при успешной карточке подтверждённая утечка CSV дала 10. При отсутствии второго PR экспорт получил `not_verified` и запуск дал 20 |
| T54 | `TestT54_CrossServiceSHA`, `TestT54_CrossService`, `TestT22_EventRecovery` | Состав участников, SHA и корреляция | verified_offline · подменённый SHA дал `invalid`, недостающий или лишний участник исключает зачёт. Живой межсервисный стенд не запускался |
| T54 | `TestT54_APIContract`, `TestT81_SnapshotRefs`, `TestT81_InvalidContracts` | Источник OpenAPI | verified_offline · версия и происхождение зафиксированы, ошибки формата и ссылок обнаружены. Сопоставление схем с ответами живого API не проверено |
| T87 | `TestT87_RegistryOperation`, `TestT87_SyntheticCLI`, `TestT87_ExternalCLI` | Контракт CLI и повторное чтение доказательства | verified_offline · проверены успешная запись, дубль и неверный exit, различия потоков, подмены компонента и сборки, неизвестная версия и лишнее сообщение. Сбой адаптера не приписан продукту |
| T87 | `TestT22_T87_PinnedImage`, `TestT87_LiveCLI` | Изоляция и происхождение образа | verified_live · TestT87_LiveCLI прошёл в OCI. Отказ при отсутствии образа проверен офлайн |
