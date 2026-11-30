package domainModel

import "github.com/google/uuid"

type UserID uuid.UUID

func NewUserID() UserID { return UserID(uuid.New()) }

type User struct {
	ID   UserID
	Name string
	Role Role
}

type Role string

const (
	RoleClient     Role = "client"     // Клиент
	RoleOwner      Role = "owner"      // Организатор мероприятия
	RoleController Role = "controller" // Контролёр
)
