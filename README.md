# Lead Intake API (Go)

Лёгкий REST API / webhook-сервис приёма заявок на **Go** с валидацией, сохранением в хранилище, per-IP rate-limiting и фоновой отправкой уведомлений в **Telegram** через worker pool с **graceful shutdown**.

## Возможности
- **Чистая стандартная библиотека Go** — ноль внешних зависимостей, быстрая сборка в один бинарник без CGO.
- **Строгая валидация** JSON-заявок (`DisallowUnknownFields`, лимит тела 64 KiB, обязательное имя + телефон или email, проверка формата email).
- **Персистентность** за интерфейсом `store.LeadStore` (готовая реализация `FileStore` с атомарной записью на диск — легко заменить на PostgreSQL или SQLite).
- **Per-IP rate limiter** (token bucket с burst и очисткой неактивных записей, возвращает `429 Too Many Requests` + `Retry-After`).
- **Фоновый worker pool** с буферизованной очередью, ретраями (exponential backoff) и сохранением статуса доставки (`pending` / `sent` / `failed`).
- **Dry-run режим** — без `TELEGRAM_BOT_TOKEN` уведомления пишутся в лог.
- **Graceful shutdown** по `SIGINT`/`SIGTERM`: сначала останавливается HTTP-сервер, затем дожидаемся завершения очереди уведомлений.
- **Защищённые админ-эндпоинты** (`X-API-Key` или `Authorization: Bearer`) для просмотра списка заявок.

## Архитектура

```mermaid
flowchart LR
    Client["Форма / Webhook"] --> RL["Rate Limiter (per-IP)"]
    RL --> API["POST /api/v1/leads"]
    API --> Store["LeadStore (JSON / DB)"]
    API -->|"202 Accepted"| Client
    API --> Queue["Buffered Queue"]
    Queue --> Workers["Worker Pool (retries + backoff)"]
    Workers --> TG["Telegram Bot API"]
    Workers -->|"sent / failed"| Store
```

## Эндпоинты

| Метод | Путь | Описание |
|---|---|---|
| `GET` | `/health` | Проверка живости и глубина очереди уведомлений |
| `POST` | `/api/v1/leads` | Приём заявки (webhook), ответ `202 Accepted` |
| `POST` | `/webhook/leads` | Алиас для `POST /api/v1/leads` |
| `GET` | `/api/v1/leads` | Список заявок (требует `ADMIN_TOKEN`, фильтры `?status=sent&limit=20`) |
| `GET` | `/api/v1/leads/{id}` | Получение заявки по ID (требует `ADMIN_TOKEN`) |

## Быстрый старт

```bash
# Тесты (с проверкой гонок)
go test -race -v ./...

# Запуск в dry-run режиме (уведомления в консоль)
ADMIN_TOKEN=dev-secret go run ./cmd/server
```

### Пример отправки заявки

```bash
curl -X POST http://localhost:8080/api/v1/leads \
  -H 'Content-Type: application/json' \
  -d '{
    "name": "Анна",
    "phone": "+79991234567",
    "email": "anna@example.com",
    "source": "landing-page",
    "message": "Нужна консультация по интеграции"
  }'
```

### Просмотр заявок

```bash
curl -H 'X-API-Key: dev-secret' http://localhost:8080/api/v1/leads
```

## Переменные окружения

| Переменная | По умолчанию | Описание |
|---|---|---|
| `ADDR` | `:8080` | Адрес прослушивания HTTP |
| `DATA_FILE` | `data/leads.json` | Путь к файлу хранилища |
| `WORKERS` | `4` | Количество воркеров уведомлений |
| `QUEUE_SIZE` | `128` | Размер очереди уведомлений |
| `RATE_LIMIT_PER_MIN` | `30` | Лимит заявок в минуту с одного IP |
| `RATE_LIMIT_BURST` | `10` | Допустимый burst с одного IP |
| `ADMIN_TOKEN` | `""` | Токен для `GET /api/v1/leads*` (пустой — эндпоинты отключены) |
| `TELEGRAM_BOT_TOKEN` | `""` | Токен Telegram-бота (пустой — dry-run в лог) |
| `TELEGRAM_CHAT_ID` | `""` | Chat ID для уведомлений |

## Docker

```bash
docker build -t lead-intake-api .
docker run -d -p 8080:8080 \
  -e ADMIN_TOKEN="придумайте_пароль" \
  -e TELEGRAM_BOT_TOKEN="ваш_токен" \
  -e TELEGRAM_CHAT_ID="ваш_chat_id" \
  -v $(pwd)/data:/app/data \
  lead-intake-api
```
