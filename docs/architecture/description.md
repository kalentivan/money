## Архитектура проекта
Коротко: это билетная платформа, бэкенд на Go.

[C4](docs/architecture/C4_v2.png)  
[Use Cases](docs/architecture/useCases.png)

Сервисы:
- main (основной сервис)
- payments (мок платёжного шлюза)
- notifications (консьюмер уведомлений)
- UI (web интерфейс, SPA)

### Main
##### Контейнеры
- БД (PostgreSQL)
- Приложение (бэкенд на Go 1.27.1)

##### Архитектура
Clean/Hexagonal: 
internal/core/domain (бизнес сущности), 
internal/core/application/usecases (конкретные пользовательские сценарии, имплементация с учётом выбранной инфраструктуры сервиса), 
internal/core/ports (интерфейсы адаптеров), 
internal/adapters (адаптеры - конкртеные имплементации, реализующие интерфейс)

### Payments
### Notifications
