# Tasks

## 1. Контракт и инфраструктура
- [ ] 1.1 Проверить версию и контракт pgqueue, способ транзакционного enqueue, lease/retry и миграций; записать решение.
- [ ] 1.2 Проверить разрешение на использование OCR, запуск весов и зависимости.
- [ ] 1.3 Добавить POST /recognize, валидацию и обработку ошибок, безопасную загрузку изображения; загрузка моделей один раз.
- [ ] 1.4 Настроить внутренний Compose service, env, health/readiness, timeout.

## 2. Хранение и фоновые задачи
- [ ] 2.1 Goose migration receipts/receipt_items, constraints и indexes; миграции pgqueue.
- [ ] 2.2 Модели и репозиторий; атомарная постановка задачи и дедупликация Telegram message.
- [ ] 2.3 Go HTTP client: контракт, таймаут, валидация, retry classification.
- [ ] 2.4 Worker: загрузка чека, recognition, атомарное сохранение, retry/backoff, failure/recovery, идемпотентность.
- [ ] 2.5 Photo handler, подтверждение, уведомление, /receipt с owner scope.

## 3. Проверка и DoD
- [ ] 3.1 Unit-тесты клиента через httptest (200, 422, 503, timeout, malformed JSON, overflow).
- [ ] 3.2 Integration tests: миграции, атомарный enqueue, повтор сообщения, повтор job после commit, rollback сохранения, restart worker, exhausted retry, чужой чек.
- [ ] 3.3 End-to-end smoke: реальное фото → чек и позиции в PostgreSQL → сообщение Telegram; проверить отсутствие новых debts.
- [ ] 3.4 README: OCR API, конфиг, запуск, ограничения цен/точности, тестовые данные; go test ./..., go vet ./..., Python tests. Этап 3 только после успешного smoke test.
