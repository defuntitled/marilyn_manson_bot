# Design

## Context

Исходные файлы: `internal/repository/repository.go`, `sql_queries.go`, `internal/model/debt.go`, `internal/server/handlers.go`, `pkg/postgres/postgres.go`, `migrations/init_table.sql`, `docker-compose.yaml`. Код использует pgx, пул по умолчанию 1, JSONB SQL и version. `active=1`, `paid=2` вследствие iota после currency; значения явно закрепить, не менять старые строки.

## Goals / Non-Goals

Стабильный CRUD существующего объёма (без нового DELETE), миграции, безопасный запуск. Не добавлять OCR, GORM, новые бизнес-функции. Никнейм остаётся локальной меткой контакта владельца, не подтверждённой Telegram-личностью.

## Decisions

- Goose: `00001_create_debts.sql` с Up/Down; перенести исходный DDL, проверить существующую схему перед baseline. Для чистой БД обычный up; для legacy — резервная копия, сверка типов/индексов, идемпотентный baseline с проверками, затем up. Не подделывать goose_db_version. Down baseline потенциально удаляет данные: не запускать на рабочей БД.
- `00002_debt_constraints.sql`: NOT NULL amount/currency, CHECK amount > 0, status IN (1,2), version >= 1; сначала проверка legacy. Сохранить частичный уникальный индекс. Индекс для выборки по collector_id и активному статусу при необходимости.
- Compose: PostgreSQL credentials через env, healthcheck, одноразовый migrator с goose up; bot depends_on успешное завершение мигратора. Не публиковать порт БД без необходимости; секреты не коммитить.
- Репозиторий: прямой SELECT по collector_id, debtor_id, status; параметризованные SQL; defer rollback сразу после BeginTx, проверять commit и RowsAffected. Для /add использовать атомарный INSERT ... ON CONFLICT по частичному уникальному индексу DO UPDATE SET amount = debts.amount + EXCLUDED.amount, version = debts.version + 1, updated_ts = NOW(); возвращать результат. Закрытие через version CAS или условный UPDATE активной строки; не игнорировать конфликт. Не начинать транзакцию для одиночного SQL без необходимости.
- Обработчики: strings.Fields, точное число аргументов, нормализация @никнейма (lowercase), валидация суммы в пределах INTEGER, проверка переполнения общей суммы через БД; при legacy коллизиях после нормализации остановить миграцию и разрешить явно. Ошибки пользователю без SQL и персональных данных, контекст с timeout. Все операции scoped owner; убрать сырые payload из логов.
- Проверка соединения через Ping с deadline; конфиг валидировать; graceful shutdown по возможности без глобального init с сетью.
- Бот получает токен Telegram и строку подключения к PostgreSQL только через переменные окружения сервиса `TELEGRAM_TOKEN` и `PG_CONNECT_STRING`. Для прежних файлов YAML продолжают действовать настройки тайм-аута и уровня журнала.

## Risks / Trade-offs

Старые ники могут изменяться, совпадать или не принадлежать реальным аккаунтам; бот ведёт личный реестр, не подтверждает обязательства. Полный DELETE, редактирование, история, ORM и презентация остаются отдельным scope. При legacy несовместимости миграцию остановить, не удалять данные.

## Migration Plan

Backup → проверить схему/данные → Goose baseline → ограничения → запуск → smoke test. Rollback приложения возможен при совместимой схеме; восстановление destructive migration только из backup.
