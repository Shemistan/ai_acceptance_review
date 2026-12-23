# CI и автономная проверка

[Workflow](../.github/workflows/ci.yml) выполняется при push и pull request на Ubuntu amd64 и macOS arm64. Версия Go берётся из go.mod. Только подготовка окружения получает инструмент и модули. Для офлайн-машины заранее подготовьте Go 1.27.5 и кэш по go.sum. Для тестов нужны Git, Make, Bash, patch, shasum и поддержка race с системным C-компилятором. Для поставляемого CLI cgo отключён.

```sh
export GOFLAGS=-mod=readonly GOPROXY=off GOTOOLCHAIN=local
make build fmt-check
go vet ./...
go test ./...
go test -race ./...
make test-contracts test-e2e test-plugins test-discovery test-routing test-host-contracts test-eval demo
make dist
cp dist/SHA256SUMS tmp/first
make dist
cmp tmp/first dist/SHA256SUMS
(cd dist && shasum -a 256 -c SHA256SUMS)
```

Часть тестов создаёт локальную историю Git в одноразовых каталогах. `make demo` обновляет синтетические отчёты. Поле `input_digest` привязано к временному проекту и меняется при повторе демо. `make test-eval` повторяет расчёт метрик и вызывает CLI на наборе из 20 пар без внешних моделей. Данные эксперимента описаны в [evaluation.md](evaluation.md). `go test -count=1 ./internal/delivery` проверяет примеры и соответствие имён тестов матрице.

## Отдельные проверки

- Для OCI подготовьте отдельно доверенный кэш зависимостей Go и Docker Engine с Unix-сокетом. Для теста PostgreSQL нужен локальный `postgres:16`. Проверки не загружают отсутствующие образы. Подробности в [описании стенда](notes/sandbox.md).
- `make test-sandbox` запускает `test-backend` (contacts, members, orders), `test-web` и `test-fullstack` (learning). Отдельно доступны `make test-oci-live` и `go test -tags sandbox -count=1 -v ./internal/checks/m4 -run Live`. При прямом запуске Go проверяйте SKIP в журнале.
- Для диагностики Chrome вне ограниченной среды есть `make test-browser-live`. Для измерения на хосте с Docker — `TASKCHECK_ALLOW_HOST_BROWSER=1 make test-web`. Рабочего браузера OCI пока нет.
- После разрешения на расход и [проверки транспорта](cli-compatibility.md) запустите `TASKCHECK_LIVE=1 TASKCHECK_PROFILE=solo make test-live`. Эти цели не входят в CI. Отсутствие разрешения или необходимой среды обозначается SKIP с причиной и ненулевым кодом Make. `ALLOW_SKIP=1` разрешает пропуск. Ошибка проверки остаётся ошибкой.

## Если TaskCheck проверяет другой проект

Закрепите доверенные версии требований, политики и ожидаемый снимок. Принимайте только завершённую актуальную приёмку с кодом 0, `accepted` или `accepted_with_notes`, `complete=true`, без обязательных пробелов, с `simulation=false` и `evaluation=false`. Для обязательного поведения нужно `execution=real`. Проверка в коде — [AcceptCI](../internal/verdict/verdict.go). Успешные команды чтения, демо и сравнения стратегий не разрешают слияние.
