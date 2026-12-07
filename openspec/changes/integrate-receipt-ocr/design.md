# Design

## Context

OCR `nekiynekit/reciept-dissection`: `app.py` содержит GET /run_task(file_id), GET /get_bill(task_id), task_pool в памяти и потоки; `cook_the_bill` возвращает пары названий и цен. YOLO/EasyOCR/TrOCR остаются без изменений. Go использует pgx. Исходный OCR скачивает фото по file_id через Telegram TOKEN.

## Goals / Non-Goals

Асинхронный для пользователя pipeline с durable queue, синхронным вызовом OCR воркером и сохранением результата. Не делать распределение, подтверждение долгов, обучение моделей, Kafka, Redis, отдельный frontend.

## Decisions

- Использовать `github.com/mickamy/pgqueue` только после проверки конкретной закреплённой версии, API, совместимости pgx/v5, транзакционного enqueue и recovery lease. Если API не позволяет атомарный enqueue с записью чека, реализовать минимальный transactional outbox в PostgreSQL либо согласовать замену; не делать две несвязанные записи. Не выдумывать API библиотеки. Миграции очереди применять официальным механизмом версии до запуска воркера, согласовать с Goose, не редактировать vendor schema произвольно.
- OCR: добавить POST /recognize с JSON `{ "file_id": "..." }`; ответ 200 `{ "items": [{"name":"Паста","price_minor":85000}] }`; 400/422 невалидное фото, 503 временная недоступность, 500 ошибка обработки. Ограничить request size, длину имени, число позиций и диапазон цен. Существующий OCR отдаёт целые RUB: явно переводить в копейки умножением на 100 с проверкой диапазона, не объявлять распознавание дробных цен без изменения модели. Невалидный/пустой результат — failure. Старые endpoints можно удалить только после проверки отсутствия других клиентов; иначе оставить deprecated. Модели загрузить один раз при старте, ограничить конкурентность до 1, таймаут скачивания, исключения в HTTP, не писать image.jpg и не логировать чек/токен. Один worker process для модели. Docker internal network, одинаковый Telegram token из env, не публиковать OCR port. Проверить build context и веса; не коммитить секреты.
- Go: `pkg/ocr` HTTP client с context, `internal/server/receipt_handler.go`, `internal/worker/receipt.go` (имена ориентировочные). Handler использует tele.OnPhoto и file_id; private chat only. HTTP timeout configurable (начально 180s), worker lease/timeout больше HTTP timeout с запасом; 3 попытки с backoff, ограничение конкурентности 1. Учитывать startup модели; отмена контекста, восстановление просроченного lease. Никакого polling OCR API.
- Goose migration: receipts(id UUID PK, owner_telegram_id BIGINT NOT NULL, chat_id BIGINT NOT NULL, telegram_message_id BIGINT NOT NULL, file_id TEXT NOT NULL, status TEXT CHECK pending/processing/recognized/failed, error_code nullable, created_at, updated_at, UNIQUE(chat_id,telegram_message_id)); receipt_items(id UUID PK, receipt_id FK ON DELETE CASCADE, position INTEGER >0, name TEXT NOT NULL, price_minor BIGINT >0, UNIQUE(receipt_id,position)). Индексы по owner/status. Не сохранять исходное фото на диске. Сумма вычисляется из позиций. Ограничить размеры для Telegram.
- В одной транзакции insert receipt и enqueue payload {receipt_id}; ключ дедупликации receipt_id. Worker читает file_id из БД. Для redelivery проверяет terminal status; запись позиций и recognized в одной транзакции с блокировкой строки / CAS. Не держать транзакцию на время HTTP. Поздний результат не перезаписывает terminal status. При ошибке классифицировать retryable/permanent; pending/processing для повторов, failed только при окончательном отказе. Падение между commit и ack безопасно. Согласовать обработку exhausted retries и reconciliation с реальным API очереди.
- Отправка результата best effort после commit, не exactly-once; `/receipt <id>` возвращает только свой чек (статус и список). Длинный список разбивать на сообщения. Уведомление о failure без внутренних ошибок.

## Risks / Trade-offs

OCR accuracy не гарантирована, существующие целочисленные цены не покрывают копейки. Модели тяжёлые, возможен долгий cold start. Сетевой timeout может оставить Python вычисление активным; ограничить concurrency. У очереди at-least-once семантика, а не exactly-once; идемпотентность обеспечивается БД. Проверить разрешение автора OCR (в исходном дереве LICENSE не виден). Если прав нет, не копировать код; согласовать интеграцию.

## Migration Plan

После этапа 1: миграции receipts/items и очереди → OCR service ready → Go worker → photo handler. Откат приложения без удаления сохранённых чеков; остановить воркер и обработчик до rollback.
