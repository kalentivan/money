# Структура базы данных Ticketing

## ER-диаграмма

Источник: [`main/infra/postgres/migrations/0001_schema.up.sql`](../main/infra/postgres/migrations/0001_schema.up.sql).

```mermaid
erDiagram
    users {
        UUID id PK
        TEXT name
        TEXT role "client | owner | controller"
    }

    events {
        UUID id PK
        UUID owner_id FK "users.id"
        TEXT title
        TEXT description
        TIMESTAMPTZ starts_at
        TIMESTAMPTZ ends_at
        TEXT status "planned | cancelled | completed"
    }

    event_seats {
        UUID id PK
        UUID event_id FK "events.id, ON DELETE CASCADE"
        TEXT row_label
        INT seat_number
        INT price
        TEXT status "free | booked | occupy"
        TIMESTAMPTZ expires_at "только для booked"
    }

    orders {
        UUID id PK
        UUID buyer_id FK "users.id"
        UUID event_id FK "events.id"
        TEXT status "pending | paid | cancelled | failed | refunded"
        INT total
        TIMESTAMPTZ hold_expires_at
        TIMESTAMPTZ created_at
    }

    order_items {
        UUID id PK
        UUID order_id FK "orders.id, ON DELETE CASCADE"
        UUID seat_id FK "event_seats.id"
    }

    tickets {
        UUID id PK
        UUID order_item_id FK, UK "order_items.id"
        TEXT code UK
        TEXT status "valid | used | refunded"
    }

    outbox {
        BIGINT id PK
        UUID message_id UK
        TEXT message_type
        JSONB payload
        TIMESTAMPTZ created_at
        TIMESTAMPTZ available_at
        TIMESTAMPTZ published_at
        INT attempts
    }

    inbox {
        TEXT consumer PK
        UUID message_id PK
        TIMESTAMPTZ processed_at
    }

    users ||--o{ events : "owner_id"
    users ||--o{ orders : "buyer_id"

    events ||--o{ event_seats : "event_id"
    events ||--o{ orders : "event_id"

    orders ||--o{ order_items : "order_id"
    event_seats ||--o{ order_items : "seat_id"

    order_items ||--o| tickets : "order_item_id"
```

> `outbox` и `inbox` не имеют внешних ключей — это инфраструктурные таблицы
> паттернов Outbox/Inbox.

## 1. users — Пользователи

Хранит пользователей системы и их роли.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор пользователя |
| `name` | Имя пользователя |
| `role` | Роль: `client` — покупатель, `owner` — организатор, `controller` — контролёр |

## 2. events — Мероприятия

Хранит информацию о мероприятиях.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор мероприятия |
| `owner_id` | ID организатора, создавшего мероприятие |
| `title` | Название мероприятия |
| `description` | Описание мероприятия |
| `starts_at` | Дата и время начала |
| `ends_at` | Дата и время окончания |
| `status` | Статус: `planned`, `cancelled`, `completed` |

## 3. event_seats — Места мероприятий

Хранит места, доступные для продажи на конкретном мероприятии.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор места |
| `event_id` | ID мероприятия |
| `row_label` | Обозначение ряда |
| `seat_number` | Номер места в ряду |
| `price` | Стоимость места в рублях |
| `status` | Состояние: `free` — свободно, `booked` — забронировано, `occupy` — занято |
| `expires_at` | Время окончания временной брони; заполняется только для `booked` |

## 4. orders — Заказы

Хранит заказы покупателей и информацию об их оплате.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор заказа |
| `buyer_id` | ID покупателя |
| `event_id` | ID мероприятия |
| `status` | Статус: `pending`, `paid`, `cancelled`, `failed`, `refunded` |
| `total` | Итоговая сумма к оплате |
| `hold_expires_at` | Время окончания временной брони мест |
| `created_at` | Дата и время создания заказа |

## 5. order_items — Позиции заказа

Хранит места, входящие в заказ. Одна запись соответствует одному месту.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор позиции заказа |
| `order_id` | ID заказа |
| `seat_id` | ID забронированного места |

## 6. tickets — Билеты

Хранит билеты, созданные после успешной оплаты заказа.

| Поле | Описание |
|---|---|
| `id` | Уникальный идентификатор билета |
| `order_item_id` | ID позиции заказа, к которой относится билет |
| `code` | Уникальный код билета для проверки при входе |
| `status` | Статус: `valid` — действителен, `used` — использован, `refunded` — возвращён |

## 7. outbox — Очередь исходящих событий

Хранит события, которые приложение должно отправить в брокер сообщений.

| Поле | Описание |
|---|---|
| `id` | Внутренний идентификатор записи |
| `message_id` | Уникальный идентификатор сообщения |
| `message_type` | Тип сообщения |
| `payload` | Данные события в формате JSON |
| `created_at` | Время создания события |
| `available_at` | Время, начиная с которого событие можно отправлять |
| `published_at` | Время публикации; `NULL`, если событие ещё не отправлено |
| `attempts` | Количество попыток публикации |

## 8. inbox — Обработанные входящие события

Защищает обработчики сообщений от повторной обработки одного и того же события.

| Поле | Описание |
|---|---|
| `consumer` | Название обработчика сообщений |
| `message_id` | ID обработанного сообщения |
| `processed_at` | Дата и время обработки сообщения |

---

## Основные связи между таблицами

- `users` → `events`: один организатор может создавать несколько мероприятий.
- `events` → `event_seats`: одно мероприятие содержит несколько мест.
- `users` → `orders`: один покупатель может создавать несколько заказов.
- `orders` → `order_items`: один заказ может содержать несколько мест.
- `event_seats` → `order_items`: место может входить только в одну позицию заказа.
- `order_items` → `tickets`: для одной позиции заказа создаётся один билет.