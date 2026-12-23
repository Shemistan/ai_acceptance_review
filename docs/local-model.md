# Локальная модель

Используйте [профиль local](../examples/config/local.yaml) и доверенный адаптер [external-json-v1](external-json-v1.md). Поставляемый CLI регистрирует адаптер. Веса модели и сервер в поставку не входят.

1. Установите адаптер вне проекта. Укажите абсолютный `binary` и реальный ID `model`. Файл не должен быть доступен для записи группе или остальным. Для процесса оставьте `models: local_only` и `network: offline`.
2. Проверьте, что `--help` перечисляет `probe` и `run`. Запрос `probe` версии 1 должен вернуть нужную модель и возможности `text` и `structured`. На каждое задание процесс читает один JSON со stdin и выдаёт один JSON с тем же `job_id`. Ограничьте доступ самого адаптера к сети и другим файлам средствами ОС.
3. Валидируйте копию командой `taskcheck config validate --config FILE`. После проверки прав установите её как личную конфигурацию. В корне синтетического проекта выполните `taskcheck plan --task task.md --scope worktree --dry-run`. Для обращения к настроенному процессу после согласия на обработку данных выполните `taskcheck plan --task task.md --scope worktree --explain --orchestrator local`.

Вместо `binary` можно задать один `endpoint: http://127.0.0.1:9080/taskcheck` и `privacy.network: allowlist`. Сервер должен реализовать `POST /taskcheck/probe` и `POST /taskcheck/run`. Обычному API генерации текста потребуется преобразователь. Редиректы и переход на облачный адрес запрещены. Оставьте в пуле только локальный профиль.

Офлайн-повтор — `go test -count=1 ./internal/providers/external ./cmd/taskcheck -run 'TestT20_|TestT32_CleanInstall'`. Он проверяет протокол с двойником. Качество реальной модели оценивается отдельно.
