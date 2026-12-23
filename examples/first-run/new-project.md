# Новый проект без настроенных хостов

Из корня поставки запустите проверку чистой установки и демонстрацию APP-312.

```sh
go test -count=1 -v ./cmd/taskcheck -run '^TestT32_CleanInstall$'
make demo
```

Фрагменты вывода на macOS arm64 от 2026-12-23, без префиксов журнала Go

```text
dry_run=true mode=auto changes=1 actual_calls=0
simulation=true execution=replay changes_requested (10)
simulation=true execution=replay accepted (0)
simulation=true execution=replay inconclusive (20)
```

В T32 установленный CLI читает синтетический проект через двойник Git. Единственный профиль — локальный тестовый процесс. В отдельном демо [APP-312](../../testdata/acceptance/contacts/task.md) карточка скрывает номер, старый CSV раскрывает его. Полный повтор после исправления подтверждает результат. Если строка отсутствует, доказательств недостаточно. [Отчёты](../reports/) созданы на replay.

## Повтор в своём репозитории

После установки перейдите в корень Git с локальной ревизией HEAD. Подготовьте задачу в файле `task.md`. Для черновика выберите новый путь вне проекта.

```sh
taskcheck doctor
taskcheck discover --include-untracked
taskcheck plan --task task.md --scope worktree --include-untracked --dry-run
taskcheck init --service --out ../service-draft.yaml --non-interactive
taskcheck service validate --file ../service-draft.yaml
```

При нескольких приложениях добавьте `--id` из карты проекта. Заполните пропуски черновика до утверждения. Код 2 на незаполненном контракте ожидаем. Дальше следуйте [примеру сервиса](connected-service.md).
