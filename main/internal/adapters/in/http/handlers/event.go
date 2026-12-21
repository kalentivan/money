package handlers

import (
	"net/http"
	"strings"
	"time"
	"uuid"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/response"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/event"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// Create godoc
//
//	@Summary	Создать мероприятие
//	@Description	Создаёт мероприятие от имени организатора, указанного в X-User-Id
//	@Tags		events
//	@Accept		json
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header		string				true	"ID организатора"
//	@Param		request		body		dto.CreateEventRequest	true	"Параметры мероприятия"
//	@Success	201		{object}	dto.EventIDResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	422		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/events [post]
func (h *Events) Create(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	var req dto.CreateEventRequest
	if err := decodeJSON(r, &req); err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	if strings.TrimSpace(req.Title) == "" || req.DurationSec <= 0 || req.Capacity <= 0 || req.BasePrice <= 0 {
		mapper.WriteError(w, r, mapper.ErrBadRequest)
		return
	}

	eventID, err := h.Creator.Execute(r.Context(), event.CreateInput{
		OwnerID:     model.UserID(uid),
		Title:       req.Title,
		Description: req.Description,
		StartTime:   req.StartTime,
		Duration:    time.Duration(req.DurationSec) * time.Second,
		Capacity:    req.Capacity,
		BasePrice:   model.Money(req.BasePrice),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusCreated, dto.EventIDResponse{ID: uuid.UUID(eventID).String()})
}

// Afisha godoc
//
//	@Summary	Афиша мероприятий
//	@Description	Возвращает страницу запланированных мероприятий, которые ещё не начались
//	@Tags		events
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header	string	true	"ID пользователя"
//	@Param		limit		query	int		false	"Размер страницы (1..100, default 20)"	minimum(1)	maximum(100)	default(20)
//	@Param		offset		query	int		false	"Смещение (default 0)"	minimum(0)	default(0)
//	@Success	200		{object}	dto.EventAfishaResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/events [get]
func (h *Events) Afisha(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	limit, offset, err := pagination(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	result, err := h.AfishaLister.Execute(r.Context(), event.GetAfishaInput{
		UserID: model.UserID(uid),
		Limit:  limit,
		Offset: offset,
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusOK, dto.EventAfishaFromModel(
		result.Events, result.Total, result.Limit, result.Offset,
	))
}

// Customer godoc
//
//	@Summary	Получить мероприятие для клиента
//	@Description	Возвращает публичную проекцию мероприятия; отменённые мероприятия скрыты usecase
//	@Tags		events
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header		string			true	"ID пользователя"
//	@Param		event_id	path		string			true	"ID мероприятия"
//	@Success	200		{object}	dto.EventClientResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/events/{event_id} [get]
func (h *Events) Customer(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	eventUUID, err := uuidParam(r, "event_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	eventModel, err := h.ForCustomer.Execute(r.Context(), event.GetForCustomerInput{
		CustomerID: model.UserID(uid),
		EventID:    model.EventID(eventUUID),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusOK, dto.EventClientFromModel(eventModel))
}

// Owner godoc
//
//	@Summary	Получить мероприятие организатора
//	@Description	Возвращает проекцию мероприятия только его владельцу
//	@Tags		events
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header		string			true	"ID организатора"
//	@Param		event_id	path		string			true	"ID мероприятия"
//	@Success	200		{object}	dto.EventOwnerResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/owner/events/{event_id} [get]
func (h *Events) Owner(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	eventUUID, err := uuidParam(r, "event_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	eventModel, err := h.ForOwner.Execute(r.Context(), event.GetForOwnerInput{
		OwnerID: model.UserID(uid),
		EventID: model.EventID(eventUUID),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusOK, dto.EventOwnerFromModel(eventModel))
}

// Cancel godoc
//
//	@Summary	Отменить мероприятие
//	@Description	Отменяет мероприятие и инициирует отмену неоплаченных броней через outbox
//	@Tags		events
//	@Security	UserId
//	@Param		X-User-Id	header	string	true	"ID организатора"
//	@Param		event_id	path	string	true	"ID мероприятия"
//	@Success	204		"Мероприятие отменено"
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/events/{event_id}/cancel [post]
func (h *Events) Cancel(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	eventUUID, err := uuidParam(r, "event_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	if err := h.Canceller.Execute(r.Context(), event.CancelInput{
		OwnerID: model.UserID(uid),
		EventID: model.EventID(eventUUID),
	}); err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.NoContent(w)
}
