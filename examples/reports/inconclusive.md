# inconclusive · simulation=true · evaluation=false · replay

Код 20 · original_exit=20 · complete=false · freshness=current · stale=false · запуск R-demo-000012

Использовать для слияния нельзя.
Пройдено требований — 1/2. Нарушено — 0. Ревью завершили 2/2. Пробелов — 1.
- AC-02 · not_verified · Исходный номер недоступен в CSV

Следующий шаг — Проверить ожидаемый эффект на выбранной версии.

## Снимок c3005955bc999cde4a9226de39f874f61c691ec583ef4c033d69b075a7b31174
main · branch · база 7021b0a956035bc68268998443c61d22fba4571468a53341f9489c9381ede34a · общая база 7021b0a956035bc68268998443c61d22fba4571468a53341f9489c9381ede34a · head ba58dbc546204162f73dbdf24b8de5686c6a7df4f60418dd09b2c748d6385d1b
- Вне области README.md
- Вне области card.go
- Вне области card_test.go
- Вне области export.go
- Вне области go.mod
- Вне области main.go
- Вне области openapi.yaml
- app-cdb4ee2aea69cc6a · go · .

## Требования и обязательства
- T1 · target · approved_revision · 6629519e5b73c39c87d596f382e6ab7244293ff77edf8b15e0f81f461c48d136
- **AC-01** passed · T1, строки 1–1 · «APP-312. Пользователь viewer не имеет права получать исходный телефон клиента. Скрыть номер на странице карточки. Скрыть номер в CSV-выгрузке.» → Исходный номер недоступен в карточке и API
- **AC-02** not_verified · T1, строки 1–1 · «APP-312. Пользователь viewer не имеет права получать исходный телефон клиента. Скрыть номер на странице карточки. Скрыть номер в CSV-выгрузке.» → Исходный номер недоступен в CSV
- O-095bcac1747911dd · AC-01 · http_html · Исходный номер недоступен в карточке и API · passed
- O-c9a82b7aee3d16c6 · AC-01 · http_json · Исходный номер недоступен в карточке и API · passed
- O-620db2a779b05a8d · AC-02 · http_csv · Исходный номер недоступен в CSV · not_verified
- O-ade0a3266fc1ae63 · preserve-access · check · Сохранён доступ сотрудника с разрешением · passed
- card-viewer · card-viewer · AC-01
- csv-authorized · csv-authorized
- csv-viewer · csv-viewer · AC-02
- go-tests · go-tests · AC-01

## Назначения Auto
- security-engineer · solo · selected · authz · T1 · права · authz · T1 · права
- backend-developer · solo · selected · api · AC-01 · api, AC-01@http_html, AC-01@http_json · api · AC-01 · api, AC-01@http_html, AC-01@http_json
- business-analyst · solo · selected · Критериев 2, вопросов владельцу 0 · Критериев 2, вопросов владельцу 0
- qa-engineer · solo · selected · Проверка граничных условий поведения · Проверка граничных условий поведения
- Q-backend-developer · Как вход и параметры влияют на ответ, сохранённое состояние и ошибки каждого связанного обработчика?
- Q-business-analyst · Какие условия, исключения или роли пользователя потеряны при переходе от источника к сценарию?
- Q-qa-engineer · Какие позитивные, негативные и граничные входы различают правильное и ошибочное поведение?
- Q-security-engineer · Кто получает доступ к данным или действию через каждый путь и сохраняется ли изоляция пользователей?

## Пробелы
- empty_sample · O-620db2a779b05a8d · http_csv — нет пригодного доказательства · Проверить ожидаемый эффект на выбранной версии

## Наблюдения
- card-viewer · html · candidate · double · satisfied · E-5949e0aebb133333bdf532a26b53c2cc5ba5e00837e7fd3b33ba7a61bee70937
  - phone_digits_v1 · absent → {"status":200,"media_type":"text/html","present":true,"null":false,"count":0,"phone_found":false,"target_found":true}
- card-viewer · api · candidate · double · satisfied · E-8ca304607cb1672cf649128eda3bfd224d6f1a0b261c93b521216a9df2334b04
  - phone_digits_v1 · absent → {"status":200,"media_type":"application/json","present":true,"null":false,"count":0,"phone_found":false,"target_found":true}
- csv-authorized · privileged · candidate · double · satisfied · E-32d9d9a1a2ec1ca6918f5d818df9205788a4b64cec625d94846481e2fb542447
  - phone_digits_v1 · present → {"status":200,"media_type":"text/csv","present":true,"null":false,"count":0,"phone_found":true,"target_found":true}
- csv-viewer · export · candidate · double · not_observed · empty_sample · E-befc36c73acd7396899893b886860f790c1bd16cdee8e5b20281091640be2bd5
  - phone_digits_v1 ·  → {"status":200,"media_type":"text/csv","present":false,"null":false,"count":0}
- go-tests · executed · candidate · double · not_observed · sensitivity_unverified · E-aab7c069288ec6bcada3020ee04e24f03f9732c618688468e975f74a05b3cade
  - test_pass_v1 · fresh pass → {"test_digest":"b7f9d7e7655cf6853842633cac379fcf0b9db9f950d8e8214b6d6c3067a1b979","present":false,"null":false,"count":1,"package":".","exit":0,"tests":&#91;{"name":"TestCard","status":"pass"}&#93;}

## Задания и расходы

2026-12-23 00:00:00 +0000 UTC — 2026-12-23 00:00:00 +0000 UTC. Вызовов 7/12, проверок исполнено 4. Цена неизвестна.
- audit-1 · requirements-auditor · solo → solo · recording · succeeded · 1 выз. 
- extract-1 · requirements-extractor · solo → solo · recording · succeeded · 1 выз. 
- plan-1 · planner · solo → solo · recording · succeeded · 1 выз. 
- review-backend-developer · backend-developer · solo → solo · recording · succeeded · 1 выз. 
- review-business-analyst · business-analyst · solo → solo · recording · succeeded · 1 выз. 
- review-qa-engineer · qa-engineer · solo → solo · recording · succeeded · 1 выз. 
- review-security-engineer · security-engineer · solo → solo · recording · succeeded · 1 выз. 
