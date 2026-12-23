# TaskCheck v3.0 · журнал поставки

Объём текущей работы ограничен M0. Для следующих этапов `blocked` означает, что реализация вне текущего задания. Имена будущих тестов плановые. Команды Live требуют отдельного разрешения и синтетического окружения.

| Этап | Статус | Критерии | Команды проверки | Фактический результат | Следующий шаг |
|---|---|---|---|---|---|
| M0 | verified_offline | Строгий YAML, доверие, CLI, снимок Git, индекс манифестов, doctor, локальный план | `make build check race` | Сборка, формат, vet, тесты и race прошли. T01–T03 зелёные | M1 по отдельному заданию |
| M1 | blocked | От тикета до кодов §12 на двойнике, слепая сверка, обязательства, Auto, редакции, очередь, SQLite и отчёты | `make check race test-contracts test-e2e demo` | Не запускался | Встроить роли и промпты, проверить все ветви вердикта и служебные коды |
| M2 | blocked | MVP на пяти проектах, семь ролей, два CLI и оба хоста, лимиты, оспаривание, полный повтор | `make check race test-sandbox test-live test-eval` | Не запускался | Пройти M2.1–M2.6 по порядку |
| M2.1 | blocked | Первый CLI, приватность, ключ запуска, Go и HTTP в OCI, contacts и members дают 10 → 0 → 20 | `make test-contracts test-backend test-live` | Не запускался | Зафиксировать образы, рецепты, три отчёта и fix-prompt |
| M2.2 | blocked | Индекс Go и Web, OpenAPI, подключение и probe, четыре условия orders | `make test-discovery test-backend` | Не запускался | Проверить схемы реестра и сценариев, заморозить операции до тикета |
| M2.3 | blocked | JS/TS, Chromium, поведение и геометрия web отдельно от PNG на двух ширинах | `make test-web` | Не запускался | Закрепить браузер, шрифты, эталоны и манифест |
| M2.4 | blocked | learning на одном снимке, разные ученики, повторный вход, независимый API, смена ролей | `make test-fullstack test-routing` | Не запускался | Сверить попытки и политику доступа |
| M2.5 | blocked | Второй CLI, обёртки, изоляция контекста, повтор доставки, один профиль и смена оркестратора | `make test-plugins test-host-contracts test-live` | Не запускался | Записать версии и матрицу совместимости |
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

## Матрица §17

| ID | Этап | Тест | Статус |
|---|---|---|---|
| T01 | M0 | `TestT01_StrictYAML` | verified_offline |
| T02 | M0 | `TestT02_DryRunIsLocal`, `TestT02_LocalFileAndEmptyChanges`, `TestT02_ExportDoesNotModifyCheckout` | verified_offline |
| T03 | M0 | `TestT03_GitScopes`, `TestT03_SourceChanged` | verified_offline |
| T04 | M1 | `TestT04_BlindPacket` | blocked |
| T05 | M1 | `TestT05_OutsideDiff` | blocked |
| T06 | M3 | `TestT06_MatrixIsolation` | blocked |
| T07 | M1 | `TestT07_AutoProfile` | blocked |
| T08 | M1 | `TestT08_MissingRequirements` | blocked |
| T09 | M1 | `TestT09_FindingIdentity` | blocked |
| T10 | M1 | `TestT10_PartialBlocker` | blocked |
| T11 | M1 | `TestT11_StableReport` | blocked |
| T12 | M2 | `TestT12_CLIResults` | blocked |
| T13 | M2 | `TestT13_BillingIsolation` | blocked |
| T14 | M2 | `TestT14_Adjudication` | blocked |
| T15 | M2 Live | `TestT15_HostLaunch` | blocked |
| T16 | M3 | `TestT16_ProfileModes` | blocked |
| T17 | M3 | `TestT17_CostReservation` | blocked |
| T18 | M3 | `TestT18_ResumeBudget` | blocked |
| T19 | M3 | `TestT19_RoleInheritance` | blocked |
| T20 | M3 | `TestT20_ExternalModel` | blocked |
| T21 | M2 | `TestT21_Contacts` | blocked |
| T22 | M4 | `TestT22_EventDuplicate` | blocked |
| T23 | M2 | `TestT23_VisualGap` | blocked |
| T24 | M2 | `TestT24_Sandbox` | blocked |
| T25 | M4 | `TestT25_RemoteRevision` | blocked |
| T26 | M5 | `TestT26_ReuseIntegrity` | blocked |
| T27 | M5 | `TestT27_FindingLifecycle` | blocked |
| T28 | M5 | `TestT28_Contribution` | blocked |
| T29 | M5 | `TestT29_ProjectMemory` | blocked |
| T30 | M2 | `TestT30_SecretIsolation` | blocked |
| T31 | M1 | `TestT31_StaleInputs` | blocked |
| T32 | M6 | `TestT32_CleanInstall` | blocked |
| T33 | M1 | `TestT33_CompoundAudit` | blocked |
| T34 | M2 | `TestT34_FormattedPhone` | blocked |
| T35 | M1 | `TestT35_WeakEvidence` | blocked |
| T36 | M2 | `TestT36_ControlSensitivity` | blocked |
| T37 | M2 | `TestT37_BlockerOrder` | blocked |
| T38 | M4 | `TestT38_MissingSubject` | blocked |
| T39 | M1 | `TestT39_ExistingDefect` | blocked |
| T40 | M5 | `TestT40_NewRoute` | blocked |
| T41 | M2 | `TestT41_StubTest` | blocked |
| T42 | M2 | `TestT42_ConflictingAttempts` | blocked |
| T43 | M2 Live | `TestT43_CodexContext` | blocked |
| T44 | M2 | `TestT44_HostPrivacy` | blocked |
| T45 | M2 | `TestT45_Members` | blocked |
| T46 | M4 | `TestT46_CIBuild` | blocked |
| T47 | M1 | `TestT47_PlanRevision` | blocked |
| T48 | M1 | `TestT48_TargetContext` | blocked |
| T49 | M2 | `TestT49_FullRecheck` | blocked |
| T50 | M2 | `TestT50_CardAPI` | blocked |
| T51 | M2 | `TestT51_GoCache` | blocked |
| T52 | M2 | `TestT52_FixPrompt` | blocked |
| T53 | M2 | `TestT53_EvalMetrics` | blocked |
| T54 | M4 | `TestT54_BundleRevision` | blocked |
| T55 | M2 | `TestT55_FeatureFlag` | blocked |
| T56 | M4 | `TestT56_Mutations` | blocked |
| T57 | M2 | `TestT57_Orders` | blocked |
| T58 | M1 | `TestT58_RequirementsAuthority` | blocked |
| T59 | M2 | `TestT59_CrossRowLeak` | blocked |
| T60 | M2 | `TestT60_InvalidComparator` | blocked |
| T61 | M2 | `TestT61_StaticProof` | blocked |
| T62 | M2 | `TestT62_EvaluationMask` | blocked |
| T63 | M2 | `TestT63_RequestReplay` | blocked |
| T64 | M2 | `TestT64_HostLabels` | blocked |
| T65 | M2 | `TestT65_ContextProbe` | blocked |
| T66 | M4 | `TestT66_OfflineSources` | blocked |
| T67 | M2 | `TestT67_ForbiddenExport` | blocked |
| T68 | M1 | `TestT68_PolicyObligations` | blocked |
| T69 | M2 | `TestT69_OrderIdentity` | blocked |
| T70 | M2 | `TestT70_ButtonClipping` | blocked |
| T71 | M2 | `TestT71_ReferenceMismatch` | blocked |
| T72 | M2 | `TestT72_FilterResult` | blocked |
| T73 | M2 | `TestT73_ProgressPersistence` | blocked |
| T74 | M2 | `TestT74_StudentIsolation` | blocked |
| T75 | M2 | `TestT75_AttemptIdentity` | blocked |
| T76 | M2 | `TestT76_AutoSpecialists` | blocked |
| T77 | M2 | `TestT77_MandatorySecurity` | blocked |
| T78 | M2 | `TestT78_TransferIsolation` | blocked |
| T79 | M2 | `TestT79_MonorepoDiscovery` | blocked |
| T80 | M2 | `TestT80_ServiceApproval` | blocked |
| T81 | M2 | `TestT81_OpenAPI` | blocked |
| T82 | M2 | `TestT82_ScenarioTypes` | blocked |
| T83 | M2 | `TestT83_UnknownStack` | blocked |
| T84 | M2 | `TestT84_StableRouting` | blocked |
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
