---
name: recheck
description: Проверить исправления по прошлому запуску.
disable-model-invocation: true
---

Только по явной команде пользователя. При TASKCHECK_INSIDE_RUN, TASKCHECK_CHILD или local_only остановись.
Из корня проекта вызови через /bin/bash "${CLAUDE_PLUGIN_ROOT}/scripts/host.sh". Передавай аргументы отдельно.

Выполни `recheck RUN_ID [HEAD]` для указанного запуска. По умолчанию используется HEAD.
При потере ответа или повторной доставке вызывай только `status --request-id KEY`, без ключа — `status`. Не запускай заново.

Покажи только host-summary, сохрани simulation и evaluation в начале. Не меняй вердикт, не выполняй open. Ошибка или отсутствие ответа не означают успех.
