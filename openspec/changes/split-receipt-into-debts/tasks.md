# Tasks

## 1. База и доменная модель
- [ ] 1.1 Goose migration для assignments, allocations и новых статусов; FK, CHECK, уникальность и индексы.
- [ ] 1.2 Реализовать транзакционный repository API с общим tx; owner-scoped lock receipt.
- [ ] 1.3 Реализовать редактирование позиций, назначения, расчёт preview и проверки денежных диапазонов.
- [ ] 1.4 Реализовать атомарный confirm с audit snapshot и идемпотентностью; cancel.

## 2. Telegram UX
- [ ] 2.1 Зарегистрировать команды /item, /assign, /preview, /confirm, /cancel и обновить /receipt.
- [ ] 2.2 Добавить /delete и /delete_confirm для допустимых ручных долгов, /start и /help.
- [ ] 2.3 Понятные сообщения об ошибках и неназначенных позициях; private chat only; разбивка длинных списков.

## 3. Проверка и DoD
- [ ] 3.1 Unit tests: парсинг, агрегирование, self, повторное назначение, неверная цена, переполнение.
- [ ] 3.2 Integration tests: incomplete, foreign owner, concurrent confirm, rollback посередине, confirm после cancel, запрет изменений confirmed, audit snapshot после /close, FK delete restriction.
- [ ] 3.3 E2E: фото → распознавание → исправление → назначение → preview → confirm → /list → /close; повтор confirm не меняет суммы.
- [ ] 3.4 Проверить ручной CRUD и регрессии этапов 1/2; go test ./..., go vet ./..., compose smoke.
- [ ] 3.5 Обновить README, ER-диаграмму, сценарий демонстрации и ограничения; зафиксировать результаты проверки.
