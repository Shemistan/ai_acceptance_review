# M2 · Поток A · Песочница OCI и сборка Go

23 декабря 2026 года. Статус потока `verified_offline`. Живая часть T24 и T51 — `blocked`. Готовность M2 в целом не оценивалась.

## Решения

### Граница сборки

Контекст. Сборка идёт на хосте. Пакет, локальный `replace`, ссылки, ассемблерные директивы и унаследованные флаги могут вывести её за пределы снимка.

Решение. `gobuild.Builder.Build` принимает очищенный каталог с корневым `go.mod`, один локальный пакет и архитектуру из `dockerapi.Client.Arch`. Во временной копии запускаем доверенный Go с отдельными HOME и GOCACHE, без cgo, VCS, workspace и загрузок. Через `go mod edit -json` проверяем версии и локальные замены до сборки. Отказываем для ссылок, специальных файлов, исключённых путей, Go из снимка и файлов ассемблера кандидата. Ассемблер допускает абсолютные пути в `#include`.

Последствия. Поддержаны Linux amd64 и arm64. Возвращаем байты ELF, SHA-256 бинарника и версию Go. На хосте бинарник не запускаем. Снимок ограничен 50 000 записями и 128 МиБ, бинарник — 128 МиБ. Нужен заранее заполненный доверенный GOMODCACHE. Используются `GOPROXY=off` и `GOFLAGS=-mod=readonly` без `-modcacherw`. Права самого кэша задаёт владелец, сборщик не меняет их и не устанавливает системную защиту от записи.

### Владение ресурсами

Контекст. Задание может включать несколько контейнеров, общую сеть и один образ. При отмене исходный контекст уже нельзя использовать для очистки.

Решение. `dockerapi.New(ctx, socket)` получает путь из доверенного `checks.engine.socket` или выбирает стандартный Unix-сокет. Версию и архитектуру определяет через `/version`. В tar входят только фиксированный Dockerfile и бинарник. `HardenedSpec` запрещает все монтирования хоста. По умолчанию сеть отключена. Для внутренней сети перед стартом проверяются ID, признак Internal и все три метки задания. Выдачи порта на хост нет.

Последствия. Вызывающий код задаёт уникальные RunID, JobID и Created, до создания образа откладывает `sandbox.Cleanup(engine, labels)` и проверяет её ошибку. При штатном завершении можно прочитать Logs после Wait. При таймауте или отмене надзор останавливает контейнер и удаляет ресурсы задания в отдельном ограниченном контексте. Reap можно повторять, в том числе для подтверждённо прерванного задания. Очистка сверяет метки локально и не выполняет глобальный prune.

### Свежесть запуска

Контекст. Собранный через `go test -c` бинарник в режиме `-test.v=test2json` пишет строки с маркером 0x16. Конвертер test2json выдаёт JSON.

Решение. `gobuild.TestArgs()` задаёт `-test.count=1 -test.v=test2json`. `ParseTestOutput` читает маркированные строки, `ParseTestJSON` — поток JSON. Оба разбора связывают начало и конец теста по пакету и имени.

Последствия. `Executed()` учитывает pass и fail, возвращает ноль при кешировании, пустой выборке и одних пропусках. Вывод кандидата недоверенный. Нужны также код выхода контейнера и независимые наблюдения.

## Проверки

| ID | Тесты | Статус и результат |
|---|---|---|
| T24 | `TestT24_HardenedSpec`, `TestT24_StopAndReap`, `TestT24_InterruptedStart` | `verified_offline` · Проверены ограничения, таймаут, отмена без Wait и обрыв старта на двойнике |
| T24 | `TestT24_Version`, `TestT24_DockerProtocol`, `TestT24_ReapOnlyOwnedResources`, `TestT24_RejectForeignNetwork` | `verified_offline` · Проверены HTTP-запросы, tar, разделение stdout и stderr, фильтрация ресурсов и проверка сети |
| T24 | `TestT24_BuildLinuxBinaries`, `TestT24_PrivateBuild`, `TestT24_RejectUnsafeInputs`, `TestT24_RejectHostInputs` | `verified_offline` · Локально собраны сервисный и тестовый ELF. Проверены окружение, очистка и отказы |
| T51 | `TestT51_TestJSON`, `TestT51_TestBinaryFrames` | `verified_offline` · Проверены аргументы, статусы, кеш, пропуски, ноль тестов и неполный вывод |
| T24, T51 | `TestT24_T51_LiveScratch` | `blocked` · SKIP на подключении к Docker. Не подтверждены запуск scratch, два HTTP-запроса из отдельных запусков теста, запрет внешнего dial и удаление ресурсов реальным Engine |

Go 1.27.5 darwin/arm64 выбран из локального кэша через PATH. Для команд заданы `GOFLAGS=-mod=readonly GOPROXY=off GOTOOLCHAIN=local GOCACHE=$PWD/tmp/gocache`.

| Команда | Фактический результат |
|---|---|
| `gofmt -l internal/sandbox internal/gobuild` | Список пуст |
| `go vet ./...` и `go vet -tags sandbox ./internal/sandbox/...` | Обе завершились без замечаний |
| `go test ./...` | PASS |
| `go test -race ./...` | PASS |
| `go test -race -count=10 ./internal/sandbox/...` | PASS, десять повторов |
| `go test -count=1 -v -tags sandbox ./internal/sandbox/...` | SKIP живого теста, код команды 0 |

Ошибка при обращении к `/version` — `Get "http://docker/version": unsupported: Docker socket unavailable: dial unix /Users/stalyzade/.docker/run/docker.sock: connect: operation not permitted`. Ограничение среды не обходили. Вместо живого Engine проверили протокол на подменном HTTP-транспорте и жизненный цикл на двойнике Engine.

Следующий шаг — повторить последнюю команду в среде с доступом к указанному Docker-сокету и убедиться, что живой тест прошёл без SKIP.

## Цели Makefile для интеграции

- `test-sandbox-offline` — `go test ./internal/sandbox/... ./internal/gobuild`.
- `test-sandbox-oci` — `go test -count=1 -v -tags sandbox ./internal/sandbox/...`. Включить в общую цель `test-sandbox` вместе с предметными наборами по §18.2.

## Проверка Claude (2026-12-23)
- Живой `go test -tags sandbox -count=1 -v ./internal/sandbox/...` в песочнице Claude
  (Docker Desktop 29.x, `$HOME/.docker/run/docker.sock`): PASS, `TestT24_T51_LiveScratch` 21.9 s.
  Внутри контейнера: uid 65534, нет docker.sock, root read-only, внешний dial отклонён,
  HTTP-проба по internal-сети — 200, таймаут срабатывает; после прогона 0 контейнеров и
  0 образов с меткой `taskcheck.run_id`. Статус T24 (OCI-часть): verified_live.
