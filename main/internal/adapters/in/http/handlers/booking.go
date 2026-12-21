package handlers

import (
	"log/slog"
	"net/http"
	"strings"
	"time"

	chimw "github.com/go-chi/chi/v5/middleware"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/ports"

	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/dto"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/mapper"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/adapters/in/http/response"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/application/usecases/booking"
	"gitlab.nordclan/multistack-go/graduation-work-4/internal/core/domain/model"
)

// Create godoc
//
//	@Summary	Забронировать места
//	@Description	Создаёт холд на выбранные места мероприятия
//	@Tags		bookings
//	@Accept		json
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header		string				true	"ID клиента"
//	@Param		request		body		dto.CreateBookingRequest	true	"Мероприятие и места"
//	@Success	201		{object}	dto.BookingResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	422		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/bookings [post]
func (h *Bookings) Create(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	var req dto.CreateBookingRequest
	if err := decodeJSON(r, &req); err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	eventUUID, err := uuidString(req.EventID)
	if err != nil || len(req.SeatIDs) == 0 {
		mapper.WriteError(w, r, mapper.ErrBadRequest)
		return
	}
	seatIDs := make([]model.SeatID, 0, len(req.SeatIDs))
	for _, raw := range req.SeatIDs {
		seatUUID, err := uuidString(raw)
		if err != nil {
			mapper.WriteError(w, r, err)
			return
		}
		seatIDs = append(seatIDs, model.SeatID(seatUUID))
	}

	result, err := h.Creator.Execute(r.Context(), booking.CreateInput{
		UserID:  model.UserID(uid),
		EventID: model.EventID(eventUUID),
		SeatIDs: seatIDs,
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusCreated, dto.BookingFromModel(result))
}

// List godoc
//
// @Summary Брони текущего покупателя
// @Tags bookings
// @Produce json
// @Security UserId
// @Success 200 {array} dto.BookingResponse
// @Failure 401 {object} dto.Problem
// @Failure 403 {object} dto.Problem
// @Router /bookings [get]
func (h *Bookings) List(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	items, err := h.Account.List(r.Context(), model.UserID(uid))
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	result := make([]dto.BookingResponse, 0, len(items))
	for _, item := range items {
		entry := dto.BookingFromModel(item)
		entry.RefundSimulated = h.RefundSimulated
		result = append(result, entry)
	}
	response.JSON(w, http.StatusOK, result)
}

// Pay godoc
//
//	@Summary	Инициировать оплату брони
//	@Description	Пишет booking.pay.request в outbox и возвращает checkout_url при подключённом AcquireMock
//	@Tags		bookings
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header	string			true	"ID клиента"
//	@Param		booking_id	path	string			true	"ID брони"
//	@Success	202		{object}	dto.BookingResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Failure	503		{object}	dto.Problem
//	@Router		/bookings/{booking_id}/pay [post]
func (h *Bookings) Pay(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	bookingUUID, err := uuidParam(r, "booking_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	result, err := h.Payer.Execute(r.Context(), booking.PayInput{
		UserID:    model.UserID(uid),
		BookingID: model.BookingID(bookingUUID),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	reply := dto.BookingFromModel(result)
	if h.Checkout != nil {
		ctx := ports.WithPaymentCorrelationID(r.Context(), chimw.GetReqID(r.Context()))
		invoice, err := h.Checkout.CreateInvoice(ctx, result.ID, time.Now())
		if err != nil {
			slog.WarnContext(ctx, "create payment checkout", "booking_id", bookingUUID, "error", err)
			mapper.WriteError(w, r, mapper.ErrPaymentUnavailable)
			return
		}
		reply.CheckoutURL = invoice.PageURL
	}
	response.JSON(w, http.StatusAccepted, reply)
}

// Cancel godoc
//
//	@Summary	Отменить бронь
//	@Description	Отменяет неоплаченную бронь и освобождает её места
//	@Tags		bookings
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header	string			true	"ID клиента"
//	@Param		booking_id	path	string			true	"ID брони"
//	@Success	200		{object}	dto.BookingResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/bookings/{booking_id}/cancel [post]
func (h *Bookings) Cancel(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	bookingUUID, err := uuidParam(r, "booking_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	result, err := h.Canceller.Execute(r.Context(), booking.CancelInput{
		UserID:    model.UserID(uid),
		BookingID: model.BookingID(bookingUUID),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusOK, dto.BookingFromModel(result))
}

// Refund godoc
//
//	@Summary	Запросить возврат билетов
//	@Description	Пишет заявку в outbox или подтверждает симуляцию возврата при тестовом AcquireMock
//	@Tags		bookings
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header	string			true	"ID клиента"
//	@Param		booking_id	path	string			true	"ID брони"
//	@Success	200		{object}	dto.BookingResponse
//	@Success	202		{object}	dto.BookingResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/bookings/{booking_id}/refund [post]
func (h *Bookings) Refund(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	bookingUUID, err := uuidParam(r, "booking_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	result, err := h.Refunder.Execute(r.Context(), booking.RefundInput{
		UserID:    model.UserID(uid),
		BookingID: model.BookingID(bookingUUID),
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	reply := dto.BookingFromModel(result)
	reply.RefundSimulated = h.RefundSimulated
	if h.RefundSimulated {
		response.JSON(w, http.StatusOK, reply)
		return
	}
	response.JSON(w, http.StatusAccepted, reply)
}

// Promo godoc
//
//	@Summary	Применить промокод к брони
//	@Description	Применяет промокод к активной брони и пересчитывает цену
//	@Tags		bookings
//	@Accept		json
//	@Produce	json
//	@Security	UserId
//	@Param		X-User-Id	header	string				true	"ID клиента"
//	@Param		booking_id	path	string				true	"ID брони"
//	@Param		request		body	dto.ApplyPromoRequest	true	"Промокод"
//	@Success	200		{object}	dto.BookingResponse
//	@Failure	400		{object}	dto.Problem
//	@Failure	401		{object}	dto.Problem
//	@Failure	403		{object}	dto.Problem
//	@Failure	404		{object}	dto.Problem
//	@Failure	409		{object}	dto.Problem
//	@Failure	422		{object}	dto.Problem
//	@Failure	500		{object}	dto.Problem
//	@Router		/bookings/{booking_id}/promo [post]
func (h *Bookings) Promo(w http.ResponseWriter, r *http.Request) {
	uid, err := userID(r)
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	bookingUUID, err := uuidParam(r, "booking_id")
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	var req dto.ApplyPromoRequest
	if err := decodeJSON(r, &req); err != nil {
		mapper.WriteError(w, r, err)
		return
	}
	if strings.TrimSpace(req.PromoCode) == "" {
		mapper.WriteError(w, r, mapper.ErrBadRequest)
		return
	}

	result, err := h.PromoApplier.Execute(r.Context(), booking.ApplyPromoCodeInput{
		UserID:    model.UserID(uid),
		BookingID: model.BookingID(bookingUUID),
		PromoCode: req.PromoCode,
	})
	if err != nil {
		mapper.WriteError(w, r, err)
		return
	}

	response.JSON(w, http.StatusOK, dto.BookingFromModel(result))
}
