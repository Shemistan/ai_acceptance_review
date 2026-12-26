# Следующая задача сервиса orders

Из корня поставки после `make build` выполните

```sh
tmp/taskcheck service validate --file testdata/registries/orders.yaml
go test -count=1 -v ./cmd/taskcheck -run '^TestT57_T69_T78_ReplayOrders$'
```

Вывод 2026-12-23 без префиксов журнала Go

```text
Контракт корректен. 39afad3aac5ecffc09af77ac232778e3aadb9111a027c7e5f8bc5be28835ccc8
orders a execution=replay observations=4 changes_requested (10)
orders b execution=replay observations=4 accepted (0)
orders c execution=replay observations=4 changes_requested (10)
orders c execution=replay observations=4 changes_requested (10)
orders partial execution=replay observations=2 inconclusive (20)
```

Демо утверждает [реестр v1](../../testdata/registries/orders.yaml) до раскрытия тикета. Проверяются JSON и CSV без флага и с `include_archived=true`. В варианте c подмена ID при прежнем размере списка обнаруживается дважды. При неполном реестре оба условия CSV остаются непроверенными. Реальные контейнеры проверяются отдельно через `make test-backend`.

## Работа с утверждённым сервисом

Из корня своего проекта проверьте подготовленный владельцем контракт. Перед первым тикетом подтвердите показанную редакцию в доверенном терминале. При следующей задаче на той же редакции повторное утверждение не требуется.

```sh
taskcheck service validate --file ../service.yaml
taskcheck service approve --file ../service.yaml
taskcheck discover --format json
taskcheck plan --task orders.md --base origin/main --head HEAD --dry-run
```

В текущем CLI `service probe --id orders` не подключён к реальному OCI-исполнителю. Для рабочих команд понадобятся разрешённый профиль и стенд. После согласования расходов выполните `taskcheck plan --task orders.md --base origin/main --head HEAD --explain --checks sandbox`, затем `taskcheck review --plan PLAN_ID`.

[Пример правки](../plan-patch.yaml) относится к плану APP-312. Используйте `taskcheck plan --revise PLAN_ID --patch FILE` с ID собственной редакции. [Согласованный набор](../approved-criteria.json) привязан к точным байтам [тикета](../../testdata/acceptance/contacts/task.md). После независимой сверки закрепите SHA-256 файла в `sources.criteria_sha256` личного конфига и передайте его через `--criteria FILE` вместе с `--task`. [Временная специализация](../temporary-role.md) передаётся планировщиком как `specializations[].markdown` с `question_id` и `reason`. Для неё родитель `sre` должен иметь обе проверки Kafka. Она живёт только в плане.
