-- Инициализация PostgreSQL.
-- Подключается через docker-compose.yml в:
-- /docker-entrypoint-initdb.d/
-- Выполняется автоматически только при первом запуске
-- PostgreSQL с пустым каталогом данных (volume).
-- При повторном запуске контейнера скрипт не выполняется.

CREATE DATABASE main;
CREATE DATABASE payments;