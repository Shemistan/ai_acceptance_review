# Поток B · M2.3 · Браузер и PNG

Статус пакетов на 2026-12-23 — `verified_offline`. Живой тест и сквозная приёмка — `blocked`.

## Решения

### Изоляция браузера

**Контекст.** Для синтетического стенда нужен локальный Chrome. В рабочем режиме засчитывается только OCI.

**Решение.** `browser.OpenHostForTest` требует тег `browser` и `TASKCHECK_ALLOW_HOST_BROWSER=1`. В остальных случаях возвращает `ErrUnsupported`. Приоритет поиска задают доверенный `Config.Chrome`, затем `TASKCHECK_CHROME`, затем путь приложения macOS или имена Chrome и Chromium в PATH на Linux. На попытку создаются временный профиль, процесс с CDP на fd 3/4 и отдельный BrowserContext. Сессию нужно закрыть через `Close`. Операции сценария выполняются последовательно. Пока сценарий ждёт ответ, отдельный обработчик принимает события и разрешает либо отклоняет запросы Fetch по схеме, хосту и порту. В журнал не попадают учётные данные, query и fragment.

**Последствия.** У наблюдений хоста указаны `host_browser` и `isolation_degraded=true`. Перехват Fetch ограничен подключённой страницей и не обеспечивает изоляцию уровня OCI. Запускать на хосте можно только синтетическую страницу теста. Двойник CDP доступен в тестах и отмечен `double`, `execution=replay`. Рабочий исполнитель без OCI должен вернуть `unsupported`.

### Достоверность наблюдений

**Контекст.** Геометрия, визуальное совпадение и поведение проверяются отдельно. Свойство CSS `text-overflow: ellipsis` может быть задано и у полностью видимого текста.

**Решение.** После загрузки нужного документа сессия создаёт изолированный контекст JS. Локаторы должны находить единственный элемент. Фиксированный CSS-селектор передаётся в DOM как данные. Измерение сохраняет режим text-overflow, ширины текста и области, отдельно отмечает выход за окно или обрезающий контейнер. Перед кликом центр должен попадать в элемент или его потомка. Для статического снимка отключаются анимации и каретка, ожидаются изображения и шрифты. Нужны два подряд идентичных PNG за 5 секунд, максимум 10 кадров.

**Последствия.** Нет автоматической прокрутки и принудительного клика. При нестабильности кадра `ErrUnstable` оставляет визуальное условие без наблюдения. Геометрию и действие можно проверить отдельно.

### Эталон и допуски

**Контекст.** Проверка не должна создавать эталон, принимать изменённый файл или масштабировать изображения для совпадения.

**Решение.** `imgcmp.Reference` описывает запись JSON манифеста v1. Поля — `reference_id`, относительный `path`, `digest` (SHA-256 в hex, возможен префикс `sha256:`), `renderer`, `viewport`, `dpr`, `state`, `fixture`, `region`, `requirement_version`, `approved_by`, `approved_at` (RFC 3339) и `tolerances`. В renderer входят браузер, версия, платформа, архитектура, отпечаток шрифтов, digest образа, локаль, часовой пояс и тема. Доверенный вызывающий код проверяет полномочия владельца, выбирает корень и запись для условия. `CompareReference` читает PNG через `os.Root`, сверяет хеш тех же байтов и сравнивает параметры с фактическими. Лимиты на PNG — 64 МиБ и 16 777 216 пикселей.

**Последствия.** Недоступный файл даёт `ErrUnavailable` для `not_observed`. Несовместимые параметры, другой размер или неверный хеш дают `invalid`. Для примера §11.5 передать `threshold=0.1`, `maxDiffPixels=0`. При указанном `maxDiffRatio` и нулевом лимите пикселей действует доля, при положительном лимите действуют обе границы. `png_pixelmatch_v1` возвращает число, долю и PNG-карту различий. Красный обозначает различия, жёлтый — исключённые по явной настройке пиксели сглаживания.

## Приёмочные проверки

Статусы относятся только к покрытой части каждого T-ID.

| ID | Тесты | Результат |
|---|---|---|
| T23 | TestT23_HostBrowserOptIn, TestT23_MissingReference, TestT23_AmbiguousLocators | `verified_offline` · недоступные средства и неоднозначность не подтверждают совпадение |
| T70 | TestT70_OriginAndNetworkLog, TestT70_ClippingAndHitTest, TestT70_PipeFraming, TestT70_PipeWrite, TestT70_Pixelmatch, TestT70_Antialiasing | `verified_offline` · протокол, редиректы, журнал, отсечение другого origin, обрезка, клик, пороги и карта PNG |
| T70 | TestT70_HostChrome | `blocked` · SKIP до запуска Chrome |
| T71 | TestT71_IncompatibleReference, TestT71_UnstableFrameKeepsGeometry | `verified_offline` · подмена, выход за корень, разные размеры и параметры, сохранение измерения после нестабильного кадра |
| T72 | TestT72_VisualMatchIndependentOfList | `verified_offline` · панель совпадает с независимым контрольным PNG, после действия в записи CDP виден недоступный курс |

## Команды и фактические результаты

Go 1.27.5, darwin/arm64, `GOFLAGS=-mod=readonly GOPROXY=off GOTOOLCHAIN=local GOCACHE=$PWD/tmp/gocache`.

- `gofmt -l internal/browser internal/imgcmp` — пустой вывод.
- `go vet ./...` и `go vet -tags browser ./internal/browser` — без замечаний.
- `go test ./...` и `go test -race ./...` — прошли.
- `go test -count=5 ./internal/browser ./internal/imgcmp` — пять успешных повторов.
- `go test -tags browser -run TestT23_HostBrowserOptIn ./internal/browser` — прошёл.
- `TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags browser -count=1 -v ./internal/browser -run TestT70_HostChrome` — SKIP. Песочница отклонила создание локального слушателя с ошибкой `listen tcp4 127.0.0.1:0: bind: operation not permitted`. До Chrome дело не дошло. Геометрия и снимки 390×844 и 1440×900, клик и блокировка второго origin в живом браузере не проверены. Вместо них выполнены автономные проверки на записях CDP и сгенерированных PNG.

## Цели Makefile и следующий шаг

- `test-browser-offline` — `go test ./internal/browser ./internal/imgcmp`.
- `test-browser-host` — `TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags browser -count=1 -v ./internal/browser -run TestT70_HostChrome`. Повторить в среде с разрешённым loopback и Chrome.
- Рабочая цель `test-web` остаётся заблокированной до интеграции OCI-браузера и стенда. Проверка на хосте не заменяет её. Привязка к утверждённому дизайну владельца, полный сценарий §16.6, отчёт и коды CLI 10/0/20 выходят за пределы потока B.

## Проверка Claude (2026-12-23)
- Офлайн-тесты `go test ./internal/browser/... ./internal/imgcmp/...` — зелёные.
- Живой `TestT70_HostChrome` в песочнице Claude: httptest-порт открылся, но Chrome
  закрыл CDP pipe при старте (песочница macOS) → SKIP. Статус: blocked.
  Повтор вне песочницы: `TASKCHECK_ALLOW_HOST_BROWSER=1 go test -tags browser -count=1 -v ./internal/browser -run TestT70_HostChrome`
