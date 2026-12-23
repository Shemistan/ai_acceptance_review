# TaskCheck

Go CLI сопоставляет задачу с изменениями в Git, планирует проверки и сохраняет доказательства. Вердикт рассчитывает ядро. Если обязательную проверку провести нельзя, отчёт показывает пробел.

## Первый запуск без модели

Нужны Go 1.27.5, Git, Make, POSIX sh и подготовленный кэш модулей. В корне поставки выполните

```sh
export GOFLAGS=-mod=readonly GOPROXY=off GOTOOLCHAIN=local
make demo
scripts/install.sh
export PATH="$HOME/.local/bin:$PATH"
taskcheck --version
taskcheck doctor
```

Демо APP-312 использует записи и двойники. Сравните [утечку в CSV](examples/reports/changes_requested.md), [исправление](examples/reports/accepted.md) и [нехватку данных](examples/reports/inconclusive.md). В той же папке есть JSON. В корне проверяемого Git-проекта с локальным файлом задачи выполните

```sh
taskcheck discover
taskcheck plan --task ./task.md --scope worktree --dry-run
```

Для новых файлов добавьте `--include-untracked`. Для сравнения веток замените область на `--base origin/main --head HEAD` с уже доступными локально ревизиями. Подробнее в примерах [нового проекта](examples/first-run/new-project.md) и [подключённого сервиса](examples/first-run/connected-service.md).

## Рабочая приёмка

Скопируйте выбранный YAML вне проекта в личный каталог настроек (по умолчанию `~/.config/taskcheck/config.yaml`). Проверьте список разрешённых данных и операций. Команда `taskcheck config validate --config FILE` проверяет файл. Для облачного профиля отдельно подтвердите [совместимость CLI и изоляцию](docs/cli-compatibility.md).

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

По умолчанию профили хостов не меняются. Для установки, обновления и удаления добавляйте нужные `--claude-profile DIR` и/или `--codex-profile DIR` с отдельными каталогами. Скрипты управляют копиями в `DIR/plugins/taskcheck`. Загрузку в хост и допуск сводки выполните [отдельно](docs/hosts.md). После обновления повторите проверку версии.

Перед миграцией остановите запуски и сохраните приватную копию каталога состояния. `taskcheck purge --run RUN_ID` показывает состав удаления и запрашивает подтверждение в терминале. **`scripts/uninstall.sh --purge-data` удаляет всё состояние текущего пользователя** из `$XDG_STATE_HOME/taskcheck` (обычно `~/.local/state/taskcheck`), независимо от префикса. Настройки, утверждения в каталоге конфигурации и экспортированные файлы остаются.

[Диагностика](docs/troubleshooting.md) · [Задание на исправление](docs/fix-prompt.md) · [Новый исполнитель](docs/new-executor.md) · [Матрица T01–T88](docs/implementation-plan.md) · [Сравнение стратегий](docs/evaluation.md)
