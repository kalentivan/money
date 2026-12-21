// Package inhttp содержит входящий HTTP-адаптер с версионированным API v1.
//
//	@title			Ticketing API
//	@version		1.0
//	@description	API билетной платформы. Все прикладные запросы требуют заголовок X-User-Id.
//	@BasePath		/api/v1
//	@schemes		http https
//
//	@securityDefinitions.apikey	UserId
//	@in							header
//	@name							X-User-Id
//	@description					Идентификатор пользователя (UUID)
package inhttp
