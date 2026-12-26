---
version: 1
id: kafka-delivery
title: Доставка событий Kafka
extends: sre
signals: [kafka, consumer, offset, retry]
capabilities: [text]
check_ids: [kafka-duplicate, kafka-restart]
max_context_bytes: 64000
---
Проследи момент фиксации результата и подтверждения сообщения.
Проверь повторную доставку после остановки между этими событиями.
Покажи, где обеспечена идемпотентность и чем это подтверждено.
Отдели предположение о гарантиях брокера от наблюдаемого поведения приложения.
