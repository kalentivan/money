package model

import (
	"errors"
	"testing"
	"time"
)

// helper function to create a valid paid booking for tests
func createValidPaidBookingWithSeat(seatID SeatID) Booking {
	return Booking{
		ID:     NewBookingID(),
		Status: BookingStatusPaid,
		Seats:  []Seat{{ID: seatID}}, // Assuming Seat struct has ID field based on context
	}
}

func TestNewTicket(t *testing.T) {
	seatID := NewSeatID()

	t.Run("успешное создание билета", func(t *testing.T) {
		booking := createValidPaidBookingWithSeat(seatID)
		ticket, err := NewTicket(booking, seatID)

		if err != nil {
			t.Fatalf("Expected no error, got %v", err)
		}
		if ticket == nil {
			t.Fatal("Expected ticket to be created")
		}
		if ticket.SeatID != seatID {
			t.Errorf("Expected SeatID %v, got %v", seatID, ticket.SeatID)
		}
		if ticket.Status != TicketStatusValid {
			t.Errorf("Expected status %s, got %s", TicketStatusValid, ticket.Status)
		}
		if ticket.ID == (TicketID{}) {
			t.Error("Expected non-empty Ticket ID")
		}
	})

	t.Run("ошибка при создании билета из неоплаченной брони", func(t *testing.T) {
		booking := Booking{
			ID:     NewBookingID(),
			Status: BookingStatusPending, // Not Paid
			Seats:  []Seat{{ID: seatID}},
		}
		ticket, err := NewTicket(booking, seatID)

		if err == nil {
			t.Fatal("Expected error when creating ticket from unpaid booking")
		}
		if ticket != nil {
			t.Fatal("Expected nil ticket when error occurs")
		}
	})

	t.Run("ошибка при создании билета для места не из брони", func(t *testing.T) {
		otherSeatID := NewSeatID()
		booking := createValidPaidBookingWithSeat(otherSeatID) // Booking has different seat

		ticket, err := NewTicket(booking, seatID) // Trying to create ticket for seatID which is not in booking

		if err == nil {
			t.Fatal("Expected error when creating ticket for seat not in booking")
		}
		if ticket != nil {
			t.Fatal("Expected nil ticket when error occurs")
		}
	})
}

func TestTicket_Use(t *testing.T) {
	tests := []struct {
		name           string
		initialStatus  TicketStatus
		expectedError  error
		expectedStatus TicketStatus
	}{
		{
			name:           "успешное использование",
			initialStatus:  TicketStatusValid,
			expectedError:  nil,
			expectedStatus: TicketStatusUsed,
		},
		{
			name:           "уже использован",
			initialStatus:  TicketStatusUsed,
			expectedError:  ErrTicketCannotBeUsed,
			expectedStatus: TicketStatusUsed,
		},
		{
			name:           "уже возвращён",
			initialStatus:  TicketStatusRefunded,
			expectedError:  ErrTicketCannotBeUsed,
			expectedStatus: TicketStatusRefunded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ticket := &Ticket{
				ID:     NewTicketID(),
				SeatID: NewSeatID(),
				Status: tt.initialStatus,
			}

			err := ticket.Use()

			if !errors.Is(err, tt.expectedError) {
				t.Errorf("Expected error %v, got %v", tt.expectedError, err)
			}
			if ticket.Status != tt.expectedStatus {
				t.Errorf("Expected status %s, got %s", tt.expectedStatus, ticket.Status)
			}
		})
	}
}

func TestTicket_Refund(t *testing.T) {
	now := time.Now()

	tests := []struct {
		name           string
		initialStatus  TicketStatus
		timeToEvent    time.Duration
		expectedError  error
		expectedStatus TicketStatus
	}{
		{
			name:           "успешный возврат (за 2 часа)",
			initialStatus:  TicketStatusValid,
			timeToEvent:    2 * time.Hour,
			expectedError:  nil,
			expectedStatus: TicketStatusRefunded,
		},
		{
			name:           "успешный возврат (за 1 час 1 секунду)",
			initialStatus:  TicketStatusValid,
			timeToEvent:    1*time.Hour + 1*time.Second,
			expectedError:  nil,
			expectedStatus: TicketStatusRefunded,
		},
		{
			name:           "поздний возврат (за 30 минут)",
			initialStatus:  TicketStatusValid,
			timeToEvent:    30 * time.Minute,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusValid,
		},
		{
			name:           "поздний возврат (ровно за 1 час)",
			initialStatus:  TicketStatusValid,
			timeToEvent:    1 * time.Hour,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusValid,
		},
		{
			name:           "уже использован",
			initialStatus:  TicketStatusUsed,
			timeToEvent:    2 * time.Hour,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusUsed,
		},
		{
			name:           "уже возвращён",
			initialStatus:  TicketStatusRefunded,
			timeToEvent:    2 * time.Hour,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusRefunded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ticket := &Ticket{
				ID:     NewTicketID(),
				SeatID: NewSeatID(),
				Status: tt.initialStatus,
			}
			eventStart := now.Add(tt.timeToEvent)

			err := ticket.Refund(now, eventStart)

			if !errors.Is(err, tt.expectedError) {
				t.Errorf("Expected error %v, got %v", tt.expectedError, err)
			}
			if ticket.Status != tt.expectedStatus {
				t.Errorf("Expected status %s, got %s", tt.expectedStatus, ticket.Status)
			}
		})
	}
}

func TestTicket_CanRefund(t *testing.T) {
	now := time.Now()
	ticket := &Ticket{ID: NewTicketID(), SeatID: NewSeatID(), Status: TicketStatusValid}

	if err := ticket.CanRefund(now, now.Add(2*time.Hour)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if ticket.Status != TicketStatusValid {
		t.Fatalf("CanRefund must not change status, got %s", ticket.Status)
	}
}

func TestTicket_MarkRefunded(t *testing.T) {
	tests := []struct {
		name           string
		initialStatus  TicketStatus
		expectedError  error
		expectedStatus TicketStatus
	}{
		{
			name:           "годный билет становится возвращённым",
			initialStatus:  TicketStatusValid,
			expectedError:  nil,
			expectedStatus: TicketStatusRefunded,
		},
		{
			name:           "использованный билет вернуть нельзя",
			initialStatus:  TicketStatusUsed,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusUsed,
		},
		{
			name:           "повторно возвращать нельзя",
			initialStatus:  TicketStatusRefunded,
			expectedError:  ErrTicketCannotBeRefund,
			expectedStatus: TicketStatusRefunded,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ticket := &Ticket{
				ID:     NewTicketID(),
				SeatID: NewSeatID(),
				Status: tt.initialStatus,
			}

			err := ticket.MarkRefunded()

			if !errors.Is(err, tt.expectedError) {
				t.Errorf("Expected error %v, got %v", tt.expectedError, err)
			}
			if ticket.Status != tt.expectedStatus {
				t.Errorf("Expected status %s, got %s", tt.expectedStatus, ticket.Status)
			}
		})
	}
}
