---
name: review
description: Запустить приёмку по файлу задачи или сохранённому плану.
disable-model-invocation: true
---

Только по явной команде пользователя. При TASKCHECK_INSIDE_RUN или TASKCHECK_CHILD откажись.
При local_only на внешнем хосте или без согласия не читай файлы и не вызывай CLI.
Предложи прямой запуск в доверенном терминале. Не проси текст задачи в чате.

Используй /bin/bash и `"${CLAUDE_PLUGIN_ROOT}/scripts/host.sh"` из доверенного плагина.
Сохрани рабочий каталог проекта. Далее указаны аргументы скрипта и соответствующая команда CLI.
Передавай отдельные проверенные аргументы. Не вставляй свободный текст в shell.
FILE — относительный путь к файлу задачи. BASE и HEAD — указанные ревизии Git.

Для сохранённого плана используй `review KEY --plan PLAN_ID` → `taskcheck review --plan PLAN_ID --request-id KEY --format host-summary`. Не добавляй другие входы.

Для нового действия сначала отдельно вызови `prepare review`. Сохрани выданный request_id
как KEY в записи действия до первого вызова taskcheck. Не создавай новый ключ при повторе.

Выполни `review KEY FILE BASE HEAD` через скрипт. Он вызывает только
`taskcheck review --task FILE --base BASE --head HEAD --request-id KEY --format host-summary`.

После таймаута оболочки, потери ответа или при повторной доставке выполняй только
`status --request-id KEY` через тот же скрипт → `taskcheck status --request-id KEY --format host-summary`.
При утрате KEY или неизвестном статусе остановись. Не перезапускай работу.

Покажи только host-summary. Сначала simulation и evaluation, затем execution, review_type,
freshness и остальные поля. Не меняй вердикт, не показывай stderr и не выполняй open.
Если процесс запрещён, укажи фактическое состояние и безопасную команду для терминала.
Не считай запрет или отсутствие ответа успехом.
