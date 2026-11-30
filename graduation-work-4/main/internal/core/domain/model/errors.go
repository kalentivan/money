package domainModel

import "errors"

var (
	ErrForbidden = errors.New("403 Forbidden: недостаточно прав или доступ к чужим данным")
	ErrNotFound  = errors.New("404 Not Found: объект не найден")
)
