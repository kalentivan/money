-- ============================================================
-- TICKETING PLATFORM
-- PostgreSQL database schema
-- ============================================================

CREATE EXTENSION IF NOT EXISTS pgcrypto;
CREATE EXTENSION IF NOT EXISTS btree_gist;

-- ============================================================
-- 1. USERS
-- Пользователи системы.
-- Роль хранится непосредственно в users:
-- client     - покупатель
-- owner      - организатор
-- controller - контролёр
-- ============================================================

CREATE TABLE users (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name TEXT NOT NULL UNIQUE,
    role TEXT NOT NULL CHECK (
        role IN ('client', 'owner', 'controller')
    )
);


-- ============================================================
-- 2. EVENTS
-- Мероприятия, созданные организаторами.
-- owner_id определяет владельца мероприятия.
-- ============================================================

CREATE TABLE events (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id UUID NOT NULL REFERENCES users(id),
    title TEXT NOT NULL,
    description TEXT,
    starts_at TIMESTAMPTZ NOT NULL,
    ends_at TIMESTAMPTZ NOT NULL,
    status TEXT NOT NULL DEFAULT 'planned'
        CHECK (status IN ('planned', 'cancelled', 'completed')),

    CHECK (ends_at > starts_at)
);

CREATE INDEX events_owner_idx ON events(owner_id);
CREATE INDEX events_afisha_idx ON events(starts_at)
    WHERE status = 'planned';

-- Запрещает пересечение мероприятий одного организатора.
-- Если одно мероприятие заканчивается ровно тогда,
-- когда начинается другое, конфликта нет.

ALTER TABLE events
ADD CONSTRAINT events_no_time_overlap
EXCLUDE USING gist (
    owner_id WITH =,
    tstzrange(starts_at, ends_at, '[)') WITH &&
)
WHERE (status = 'planned');

-- ============================================================
-- 3. EVENT_SEATS
-- Места на конкретном мероприятии.
-- row_label - ряд, seat_number - номер места.
-- price - стоимость места.
--
-- status:
-- free   - свободно
-- booked - забронировано
-- occupy - занято
-- expires_at - время окончания временной брони (для booked).
-- ============================================================

CREATE TABLE event_seats (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    event_id UUID NOT NULL REFERENCES events(id) ON DELETE CASCADE,
    row_label TEXT NOT NULL,
    seat_number INT NOT NULL CHECK (seat_number > 0),
    price INTEGER NOT NULL CHECK (price >= 0),

    status TEXT NOT NULL DEFAULT 'free'
        CHECK (status IN ('free', 'booked', 'occupy')),
    expires_at TIMESTAMPTZ,

    CHECK (
        (status = 'booked' AND expires_at IS NOT NULL)
        OR
        (status <> 'booked' AND expires_at IS NULL)
    ),

    UNIQUE (event_id, row_label, seat_number),
    UNIQUE (event_id, id)
);

CREATE INDEX event_seats_event_idx ON event_seats(event_id);

CREATE INDEX event_seats_expiry_idx
    ON event_seats(expires_at)
    WHERE status = 'booked';


-- ============================================================
-- 4. ORDERS
-- Заказы покупателей.
-- Один заказ может содержать несколько мест.
--
-- status:
-- pending   - ожидает оплаты
-- paid      - оплачен
-- cancelled - отменён покупателем
-- failed    - оплата отклонена или холд истёк
-- refunded  - полностью возвращён
--
-- total - итоговая сумма к оплате.
-- hold_expires_at - время окончания временной брони.
-- ============================================================

CREATE TABLE orders (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    buyer_id UUID NOT NULL REFERENCES users(id),
    event_id UUID NOT NULL REFERENCES events(id),

    status TEXT NOT NULL DEFAULT 'pending'
        CHECK (status IN (
            'pending',
            'paid',
            'cancelled',
            'failed',
            'refunded'
        )),

    total INTEGER NOT NULL CHECK (total >= 0),

    hold_expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    UNIQUE (event_id, id)
);

CREATE INDEX orders_buyer_idx
    ON orders(buyer_id, created_at DESC);

CREATE INDEX orders_event_idx
    ON orders(event_id, status);

CREATE INDEX orders_expiry_idx
    ON orders(hold_expires_at)
    WHERE status = 'pending';


-- ============================================================
-- 5. ORDER_ITEMS
-- Места, входящие в заказ.
-- Одна строка = одно забронированное место.
-- ============================================================

CREATE TABLE order_items (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    order_id UUID NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    seat_id UUID NOT NULL REFERENCES event_seats(id),

    UNIQUE (order_id, seat_id)
);

CREATE INDEX order_items_order_idx
    ON order_items(order_id);


-- ============================================================
-- 6. TICKETS
-- Билеты, выдаваемые после успешной оплаты.
-- Один билет соответствует одному месту в заказе.
--
-- code       - уникальный код билета.
-- status: valid (действителен), used (использован), refunded (возвращён).
-- ============================================================

CREATE TABLE tickets (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),

    order_item_id UUID NOT NULL UNIQUE
        REFERENCES order_items(id),

    code TEXT NOT NULL UNIQUE
        DEFAULT upper(encode(gen_random_bytes(9), 'hex')), --A3F91B72C04D8E5F12

    status TEXT NOT NULL DEFAULT 'valid'
        CHECK (status IN (
            'valid',
            'used',
            'refunded'
        ))
);


-- ============================================================
-- 7. OUTBOX
-- Очередь событий, ожидающих публикации в брокер.
--
-- Событие и изменение заказа записываются
-- в одной транзакции PostgreSQL.
--
-- published_at IS NULL - событие ещё не опубликовано.
-- attempts - количество попыток публикации.
-- ============================================================

CREATE TABLE outbox (
    id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,

    message_id UUID NOT NULL UNIQUE,
    message_type TEXT NOT NULL,
    payload JSONB NOT NULL,

    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ,

    attempts INT NOT NULL DEFAULT 0
        CHECK (attempts >= 0)
);

CREATE INDEX outbox_pending_idx
    ON outbox(available_at, id)
    WHERE published_at IS NULL;


-- ============================================================
-- 8. INBOX
-- Защита консьюмеров от повторной обработки событий.
--
-- consumer - название консьюмера.
-- message_id - уникальный идентификатор сообщения.
-- ============================================================

CREATE TABLE inbox (
    consumer TEXT NOT NULL,
    message_id UUID NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now(),

    PRIMARY KEY (consumer, message_id)
);
