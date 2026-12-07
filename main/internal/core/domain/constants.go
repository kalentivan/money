package domain

import "time"

const (
	// MaxEventCapacity — максимальная вместимость мероприятия (бизнес-инвариант)
	MaxEventCapacity = 100

	// DefaultHoldDuration — стандартное время удержания брони
	DefaultHoldDuration = 10 * time.Minute

	// DefaultSeatsPerRow — количество мест в ряду по умолчанию
	DefaultSeatsPerRow = 10

	// MinOrganizationTime - запас времени для организации мероприятия
	MinOrganizationTime = time.Hour
)
