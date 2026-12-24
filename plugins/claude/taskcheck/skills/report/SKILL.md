---
name: report
description: Показать сводку отчёта по запуску.
disable-model-invocation: true
---

Только по явной команде пользователя. При TASKCHECK_INSIDE_RUN, TASKCHECK_CHILD или local_only остановись.
Из корня проекта вызови через /bin/bash "${CLAUDE_PLUGIN_ROOT}/scripts/host.sh". Передавай аргументы отдельно.

Выполни `report RUN_ID`. Не читай полный отчёт.

Покажи только host-summary, сохрани simulation и evaluation в начале. Не меняй вердикт, не выполняй open. Ошибка или отсутствие ответа не означают успех.
