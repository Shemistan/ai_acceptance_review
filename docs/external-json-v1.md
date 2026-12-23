# Локальный адаптер модели external-json-v1

Пакет `internal/providers/external` реализует `providers.Provider`. Нужен доверенный процесс или локальный сервер, который понимает методы `probe` и `run`. Версия протокола — целое число `1`. Это интерфейс модели. Запуск проверок через него не предусмотрен.

## Подключение

Пример для кода, который регистрирует провайдеры внутри TaskCheck. Здесь `cfg` — проверенная конфигурация владельца, `project` — корень проверяемого проекта. В профиле `local` нужны `adapter: external-json-v1`, `auth: cli`, `model: local-model`, `capabilities: [text, structured]` и допуск ID `local` в `privacy.allowed_profiles`. Имя модели должно соответствовать установленной модели сервера.

```go
adapter := &external.Adapter{
    Config: cfg,
    Project: project,
    Endpoint: "http://127.0.0.1:9080/taskcheck",
}
if _, err := adapter.Probe(ctx, cfg.Profiles["local"]); err != nil {
    return err
}
```

Сервер в примере принимает `POST /taskcheck/probe` и `POST /taskcheck/run` с `Content-Type: application/json` и возвращает HTTP 200. Поддерживается HTTP с числовым loopback IP и явным портом, включая `[::1]`. Имена DNS, параметры запроса, фрагменты и логин в URL запрещены. Прокси окружения, перенаправления и резервные адреса не используются. При `privacy.network=offline` HTTP отключён. Обычный endpoint генерации текста потребует локального преобразователя этого протокола.

Для процесса передайте в той же структуре `Binary: "/opt/taskcheck/bin/local-model-adapter"` и `Executor: runner.Local{}`, оставив `Endpoint` пустым. Программа должна находиться вне проекта. Справка `--help` перечисляет команды `probe` и `run`. Каждая команда получает один объект UTF-8 на stdin до EOF и выводит один объект на stdout. Логи допускаются только в stderr, максимум 64 КиБ. Ненулевой статус процесса означает отказ. Для каждого запуска создаётся новый приватный рабочий каталог вне проекта. Окружение ограничено, установлены временные HOME и TMPDIR, а также `TASKCHECK_CHILD=1`. Ключи и сессии пользователя не передаются.

Путь или адрес задаёт владелец отдельно для каждого назначения. В [настройках CLI](local-model.md) укажите ровно одно поле, `binary` или `endpoint`. Не берите адрес из проекта, аргументов модели или ответа `probe`. Доверенный процесс и оператор локального сервера отвечают за изоляцию модели, отсутствие телеметрии, инструментов, общей истории и пересылки запросов. Приватный рабочий каталог сам по себе не ограничивает доступ процесса к сети.

## Проба

Перед каждым `run` адаптер отправляет только `{"protocol_version":1}`. Лимит пробы — 10 секунд и 256 КиБ ответа. Пример ответа

```json
{"protocol_version":1,"models":["local-model"],"capabilities":["text","structured"]}
```

Для фиксированной модели её ID должен быть в `models`. При `model: default` сервер выбирает одну из объявленных моделей и сообщает фактический ID. Отсутствие нужной модели, версии или возможностей останавливает вызов до передачи задания.

Схемы [запроса](../schemas/v1/external_json_v1_probe_request.schema.json) и [ответа](../schemas/v1/external_json_v1_probe_response.schema.json) пробы входят в поставку.

## Задание

[Запрос run](../schemas/v1/external_json_v1_run_request.schema.json) содержит следующие поля.

| Поле | Значение |
|---|---|
| `protocol_version`, `job_id` | Версия 1 и ID ровно одного задания |
| `purpose`, `model` | Назначение задания и модель из разрешённого профиля |
| `input` | [Invocation](../schemas/v1/invocation.schema.json). Поля `job_id` и `purpose` совпадают с внешними. Содержимое `data` передаётся как данные, отдельно от `instructions` |
| `schema_id` | Имя локальной схемы полезного результата из таблицы ниже |
| `schema` | Развёрнутая схема структурированного ответа модели из `schemas.ModelResponse`. Модель возвращает объект с `job_id` и `result`. Сервер проверяет ID и переносит оба поля в ответ протокола без двойной обёртки |
| `limits` | `max_input_bytes` для сериализованного Invocation с учётом профиля, `max_output_bytes` для всего ответа и `timeout_ms` для задания. Отмена и более ранний срок родительского контекста имеют приоритет |

| purpose | schema_id |
|---|---|
| extract | criteria |
| audit | requirements_audit |
| plan | planner_response |
| review | review_result |
| skeptic, arbiter | adjudication |

Пример [ответа run](../schemas/v1/external_json_v1_run_response.schema.json) для ревью

```json
{
  "protocol_version": 1,
  "job_id": "J1",
  "status": "ok",
  "effective_model": "local-model",
  "result": {"schema_version": 1, "candidates": [], "limitations": []},
  "usage": {"tokens": 42, "estimated_cost_usd": 0},
  "error": null
}
```

Если расход неизвестен, используйте `null` для `usage` или неизвестной величины. При `error` или `refused` в поле `status` верните `result: null` и непустой безопасный текст в `error`. Ядро отклоняет сбой, второй JSON, повтор ключа, посторонние поля, неверную версию, чужой ID, подмену модели и результат вне схемы. Диагностика процесса и тело ошибки сервера в ответ вызывающей стороне не попадают. Автоматической отправки на другой адрес или профиль нет.

## Автономная проверка

`go test -count=1 ./internal/providers/external -run '^TestT20_'` запускает двоичный файл теста в режиме локального адаптера, проверяет отказы через подменяемый исполнитель и обменивается HTTP-сообщениями через `net.Pipe`. Слушающий порт, учётная запись и установленная модель не нужны.
