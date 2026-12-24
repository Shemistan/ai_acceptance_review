# TaskCheck

Go CLI сопоставляет задачу с изменениями в Git, планирует проверки и сохраняет доказательства. Вердикт рассчитывает ядро. Если обязательную проверку провести нельзя, отчёт показывает пробел.

## Быстрый старт

Понадобятся Go 1.27.5, Git, Make, Bash и штатный вход хотя бы в один CLI — Claude Code или Codex. Для сборки без сети нужен подготовленный кэш модулей. Из корня поставки выполните одну команду.

```sh
make install
```

Откройте новую сессию в корне проверяемого проекта и вызовите **`/taskcheck:review task.md`** в Claude Code или **`$taskcheck review task.md`** в Codex. Можно указать дословный текст задачи. Без задачи агент попросит путь или текст. По умолчанию сравнивается HEAD с общей базой основной ветки.

При первом запуске агент спросит, как проверять задачу. Он предложит доступные варианты — только Claude, только Codex, оба параллельно или делегирование ревью Codex при планировании и аудите в Claude. Выбор сохраняется в пользовательском `config.yaml`. Выбранные CLI могут получить требования, метаданные и фрагменты кода. Проверка расходует подписку. Хост получает сводку.

**Изоляция модели.** В host-summary и Markdown поле `model_isolation=owner_profile` означает пониженную изоляцию. В запрос могут попасть глобальные инструкции. Для строгой изоляции один раз войдите в отдельный профиль нужного CLI. После этого TaskCheck автоматически предпочитает `clean_profile`.

```sh
CLAUDE_CONFIG_DIR="${XDG_CONFIG_HOME:-$HOME/.config}/taskcheck/cli-home/claude-code" claude auth login
CODEX_HOME="${XDG_CONFIG_HOME:-$HOME/.config}/taskcheck/cli-home/codex-cli" codex login
```

Динамическим проверкам нужны Docker Engine и разрешённый рецепт. Если движок недоступен, TaskCheck выполнит статический разбор и покажет пробел. Подробнее о [командах хостов](docs/hosts.md) и [проверке изоляции](docs/cli-compatibility.md).

## Первый запуск без модели

Для локального демо выполните `make demo`. Для команд терминала добавьте `~/.local/bin` в PATH, если он там отсутствует. Установленный плагин знает путь к бинарнику.

Демо APP-312 использует записи и двойники. Сравните [утечку в CSV](examples/reports/changes_requested.md), [исправление](examples/reports/accepted.md) и [нехватку данных](examples/reports/inconclusive.md). В той же папке есть JSON. В корне проверяемого Git-проекта с локальным файлом задачи выполните

```sh
taskcheck discover
taskcheck plan --task ./task.md --scope worktree --dry-run
```

Для новых файлов добавьте `--include-untracked`. Для сравнения веток замените область на `--base origin/main --head HEAD` с уже доступными локально ревизиями. Подробнее в примерах [нового проекта](examples/first-run/new-project.md) и [подключённого сервиса](examples/first-run/connected-service.md).

## Рабочая приёмка

В терминале настройку можно выполнить через `taskcheck configure` или, например, `taskcheck configure --preset pair --non-interactive`. Команда создаёт личный файл настроек (по умолчанию `~/.config/taskcheck/config.yaml`, права 0600). Существующие настройки не заменяются. Для индивидуальных настроек доступны примеры YAML и `taskcheck config validate --config FILE`.

- Один профиль `solo` — [Claude Code](examples/config/auto.yaml) или [Codex](examples/config/codex.yaml). Для автономного процесса есть [локальный профиль](docs/local-model.md).
- Два профиля `lead` и `coder` — [Hybrid](examples/config/hybrid.yaml) для независимой проверки высокого риска, [Matrix](examples/config/matrix.yaml) для всех пар, [Manual](examples/config/manual.yaml) для явных назначений или [Budget](examples/config/budget.yaml) для ограниченного числа вызовов.
- Auto выбирает профиль по вопросу. `--orchestrator` меняет ведущего, `--reviewers` задаёт пул. Явно указанные аналитик и аудитор сохраняются. Ниже примеры для одного и двух профилей соответственно.

```sh
taskcheck review --task ./task.md --scope worktree --orchestrator solo
taskcheck plan --task ./task.md --scope worktree --explain --orchestrator coder --reviewers lead,coder
taskcheck review --plan PLAN_ID
taskcheck report RUN_ID --format md
taskcheck recheck RUN_ID --head HEAD --full
```

**Расходы.** Диагностика без `--live`, локальный план, демо и просмотр отчёта не вызывают модели. `--explain`, рабочие review, resume и recheck могут расходовать подписку или API-бюджет, включая сверку и повторы. `cost_policy: observe` не ограничивает деньги. Задайте `max_calls`, таймауты и квоты. При неизвестной цене жёсткий лимит требует проверяемой верхней границы. Перед `--retry-unknown` проверьте возможное списание.

**Изоляция.** Статическое чтение не запускает код проекта. Модель получает ограниченный пакет в отдельном процессе. Динамическим проверкам нужен разрешённый одноразовый OCI-стенд. Браузер хоста пригоден только для диагностики. Двойник помечается `simulation=true`. См. [модель доверия](docs/trust-model.md).

Для завершённого review код 10 означает блокер, 20 — недостаточно оснований, 21 — только ревью кода. Для приёмки проверяйте [условия CI](docs/ci.md) вместе с кодом 0. Отзыв хранится отдельно и сохраняет исходный вердикт.

```sh
taskcheck feedback RUN_ID FINDING_ID --decision false-positive --reason "Маска подтверждена независимой проверкой"
taskcheck feedback RUN_ID --assertion ASSERTION_ID --decision wrong-scenario --reason "Проверить также выгрузку"
```

## Обновление и удаление

`make dist` локально создаёт `dist/taskcheck-{darwin-arm64,linux-amd64,linux-arm64}` и `dist/SHA256SUMS` без публикации. Сверьте суммы через `(cd dist && shasum -a 256 -c SHA256SUMS)`. Повторная установка обновляет CLI. По умолчанию установщик собирает его из исходников. Для готовой сборки укажите, например, `--binary dist/taskcheck-linux-amd64`.

```sh
scripts/install.sh --prefix "$HOME/.local"
scripts/uninstall.sh --prefix "$HOME/.local"
```

Повторите `make install` для обновления плагинов и CLI. Установщик регистрирует локальный маркетплейс `taskcheck-local` в каждом доступном хосте. Чтобы исключить хост, используйте `scripts/install.sh --no-claude` или `--no-codex`. Скрипт удаления снимает установленные плагины и их маркетплейсы. Для нестандартного префикса повторите `--prefix` при обновлении и удалении.

Перед миграцией остановите запуски и сохраните приватную копию каталога состояния. `taskcheck purge --run RUN_ID` показывает состав удаления и запрашивает подтверждение в терминале. **`scripts/uninstall.sh --purge-data` удаляет всё состояние текущего пользователя** из `$XDG_STATE_HOME/taskcheck` (обычно `~/.local/state/taskcheck`), независимо от префикса. Настройки, утверждения в каталоге конфигурации и экспортированные файлы остаются.

[Диагностика](docs/troubleshooting.md) · [Задание на исправление](docs/fix-prompt.md) · [Новый исполнитель](docs/new-executor.md) · [Матрица T01–T88](docs/implementation-plan.md) · [Сравнение стратегий](docs/evaluation.md)
