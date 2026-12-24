---
name: setup
description: Сохранить выбранный способ проверки задач.
disable-model-invocation: true
---

Только по явной команде пользователя. При TASKCHECK_INSIDE_RUN, TASKCHECK_CHILD или local_only остановись.
Из корня проекта вызови через /bin/bash "${CLAUDE_PLUGIN_ROOT}/scripts/host.sh". Передавай аргументы отдельно.

Выполни `setup PRESET` только по выбору владельца. Если вариант не указан, уточни инструментом AskUserQuestion.
claude или codex — один CLI, pair — оба ревьюера параллельно, delegate — Claude планирует и проверяет требования, Codex рецензирует.
Выбранные CLI получат задачу, метаданные и фрагменты кода. Возможны расходы по подписке. Хост получит сводку.

Покажи только host-summary, сохрани simulation и evaluation в начале. Не меняй вердикт, не выполняй open. Ошибка или отсутствие ответа не означают успех.
